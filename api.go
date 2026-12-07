package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"postgo/internal/curl"
	"postgo/internal/engine"
	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/store"
	"postgo/internal/vars"
	"postgo/internal/workspace"
)

// API is the service the page calls.
type API struct {
	*workspace.Service
	store   *store.Store
	version string

	mu            sync.Mutex
	win           *mygo.Window
	sessionReady  bool
	closeApproved bool
	filesMu       sync.Mutex
	pending       []string

	workspaceMu  sync.RWMutex
	workspaceGen atomic.Uint64
	jar          *engine.CookieJar
	runsMu       sync.Mutex
	runs         map[string]runEntry
}

func newAPI(st *store.Store, version string, jar *engine.CookieJar) *API {
	return &API{Service: workspace.New(st), store: st, version: version, jar: jar}
}

var openHTTPFileEvent = mygo.NewEvent[string]("openHTTPFile")
var responseStreamEvent = mygo.NewEvent[model.StreamUpdate]("responseStream")

// Bootstrap returns everything the page needs at startup.
func (a *API) Bootstrap() (model.Bootstrap, error) {
	ws := a.store.Configuration()
	ws.Settings.TLSProfiles = nil
	version := a.version
	if v := mygo.App.Version(); v != "" {
		version = v
	}
	return model.Bootstrap{
		Workspace: ws,
		Version:   version,
		Platform:  runtime.GOOS,
		DataDir:   a.store.Dir(),
		AppName:   mygo.App.Name(),
		IsDev:     mygo.IsDev(),
	}, nil
}

// UpdateSession commits the layout and modified tabs in one transaction.
func (a *API) UpdateSession(delta store.SessionDelta) error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.store.UpdateSession(delta)
}

// LoadSession returns the saved page state.
func (a *API) LoadSession() (string, error) {
	data, err := a.store.LoadSession()
	return string(data), err
}

// HistoryPage returns a page of summaries for the sidebar.
func (a *API) HistoryPage(offset int, search string) (model.HistoryPage, error) {
	entries, total, err := a.store.HistoryPage(max(0, offset), 50, search, true)
	return model.HistoryPage{Entries: entries, Total: total}, err
}

// HistoryEntry opens one full history record and reconnects saved credentials.
func (a *API) HistoryEntry(id string) (model.HistoryEntry, error) {
	entry, err := a.store.HistoryEntry(id)
	if err != nil {
		return entry, err
	}
	if current, ok := a.store.SavedRequest(entry.CollectionID, entry.ItemID); ok {
		if entry.Request.Auth.Type == current.Auth.Type {
			entry.Request.Auth = current.Auth
		}
		for i, h := range entry.Request.Headers {
			if h.Value == "" {
				for _, saved := range current.Headers {
					if saved.ID == h.ID {
						entry.Request.Headers[i].Value = saved.Value
						break
					}
				}
			}
		}
	}
	return entry, nil
}

// DeleteHistory removes one history entry.
func (a *API) DeleteHistory(id string) error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.store.DeleteHistory(id)
}

// ClearHistory removes every history entry.
func (a *API) ClearHistory() error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.store.ClearHistory()
}

// SaveSettings changes global settings and applies the theme.
func (a *API) SaveSettings(settings model.Settings) error {
	if settings.TimeoutSec < 1 {
		settings.TimeoutSec = 30
	}
	if settings.TimeoutSec > 3600 {
		settings.TimeoutSec = 3600
	}
	if settings.MaxHistory < 20 {
		settings.MaxHistory = 200
	}
	if settings.MaxHistory > 2000 {
		settings.MaxHistory = 2000
	}
	switch settings.Theme {
	case "light", "dark", "system":
	default:
		settings.Theme = "system"
	}
	if rawProxy := strings.TrimSpace(settings.ProxyURL); rawProxy != "" {
		u, err := url.Parse(rawProxy)
		if err != nil {
			return fmt.Errorf("代理地址无效：%w", err)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return errors.New("代理地址无效：仅支持 http、https 或 socks5 协议")
		}
		if u.Host == "" {
			return errors.New("代理地址无效：缺少主机名")
		}
	}
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	err := a.store.UpdateMeta(func(w *model.Workspace) error {
		settings.TLSProfiles = w.Settings.TLSProfiles
		w.Settings = settings
		return nil
	})
	if err == nil {
		applyTheme(settings.Theme)
	}
	return err
}

func (a *API) TLSProfiles() []model.TLSProfile { return a.store.Settings().TLSProfiles }

func (a *API) SaveTLSProfiles(profiles []model.TLSProfile) error {
	if err := engine.ValidateTLSProfiles(profiles); err != nil {
		return err
	}
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.store.UpdateMeta(func(w *model.Workspace) error {
		w.Settings.TLSProfiles = slices.Clone(profiles)
		return nil
	})
}

// Send performs a request and records it in history.
func (a *API) Send(ctx context.Context, request model.Request, options model.SendOptions) (model.Response, error) {
	return a.send(ctx, request, options, nil)
}

func (a *API) send(ctx context.Context, request model.Request, options model.SendOptions, saveResponse func(io.Reader) (int64, error)) (model.Response, error) {
	a.workspaceMu.RLock()
	gen := a.workspaceGen.Load()
	workspace.NormalizeRequest(&request)
	scope, err := a.resolveRun(options)
	if err != nil {
		a.workspaceMu.RUnlock()
		return model.Response{}, err
	}
	prepared, paths, err := resolveAttachments(request, options.FilePath, scope)
	if err != nil {
		a.workspaceMu.RUnlock()
		return model.Response{}, err
	}
	if len(paths) != 0 && !slices.Equal(paths, options.ApprovedFiles) {
		a.workspaceMu.RUnlock()
		return model.Response{}, errors.New("发送前需要确认请求引用的本地文件")
	}
	if frozen, exists := scope.itemAuth[options.ItemID]; exists && prepared.Auth.Type == "inherit" {
		prepared.Auth = frozen
	} else {
		prepared = a.resolveRequestAuth(prepared, scope.collectionID, options.ItemID)
	}
	a.workspaceMu.RUnlock()

	source := options.Source
	if source == "" {
		source = "request"
	}
	scope.SaveResponse = saveResponse
	if win := mygo.CallerWindow(ctx); options.StreamID != "" && win != nil && saveResponse == nil {
		scope.EventStream = func(update model.StreamUpdate) error {
			update.ID = options.StreamID
			return responseStreamEvent.Emit(win, update)
		}
	}
	resp, err := engine.Send(ctx, prepared, scope.Options)
	entry := model.HistoryEntry{
		ID:            idgen.New("hist_"),
		At:            time.Now(),
		Request:       model.CloneRequest(request),
		Source:        source,
		HasScope:      true,
		CollectionID:  scope.collectionID,
		EnvironmentID: scope.environmentID,
		ItemID:        options.ItemID,
		FilePath:      options.FilePath,
		SourceTabID:   options.SourceTabID,
	}
	if err != nil {
		if ctx.Err() == nil && !request.Settings.NoLog {
			a.workspaceMu.RLock()
			if a.workspaceGen.Load() == gen {
				entry.Error = historyError(err)
				log.Printf("请求 %s 失败 (%s)", entry.ID, diagnosticKind(err))
				if logErr := a.store.AddHistory(entry); logErr != nil {
					log.Printf("history: %v", logErr)
				}
			}
			a.workspaceMu.RUnlock()
		}
		return model.Response{}, err
	}
	if !request.Settings.NoLog {
		a.workspaceMu.RLock()
		if a.workspaceGen.Load() == gen {
			entry.Response = historyResponse(resp)
			if request.Auth.Type == "inherit" && prepared.Auth.Type == "apikey" {
				model.RedactHistoryAuth(&entry, prepared.Auth)
			}
			if logErr := a.store.AddHistory(entry); logErr != nil {
				log.Printf("history: %v", logErr)
			}
		}
		a.workspaceMu.RUnlock()
	}
	return resp, nil
}

// ListCookies returns the cookies the jar will send to rawURL.
func (a *API) ListCookies(rawURL string) ([]model.Cookie, error) {
	if strings.TrimSpace(rawURL) == "" {
		return []model.Cookie{}, nil
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	return a.jar.Matching(u), nil
}

// ClearCookies empties the cookie jar.
func (a *API) ClearCookies() error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.jar.Clear()
}

func (a *API) CookieEntries() []model.StoredCookie { return a.jar.Entries() }

func (a *API) EditCookie(domain, path, name, value string) error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.jar.Edit(domain, path, name, &value)
}

func (a *API) DeleteCookie(domain, path, name string) error {
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.jar.Edit(domain, path, name, nil)
}

// TakePendingFiles returns files the OS asked PostGo to open before the
// page was ready.
func (a *API) TakePendingFiles() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	files := a.pending
	a.pending = nil
	return files
}

// OpenDataDir shows the data directory in the file manager.
func (a *API) OpenDataDir() error {
	return mygo.Shell.OpenPath(a.store.Dir())
}

// Log writes a message from the page to the app's log.
func (a *API) Log(message string) error {
	kind, _, _ := strings.Cut(strings.TrimSpace(message), ":")
	switch kind {
	case "page error", "unhandled rejection", "parse http":
		log.Printf("页面诊断：%s", kind)
	default:
		log.Print("页面诊断：前端操作失败")
	}
	return nil
}

// ParseCurl turns a pasted cURL command into a draft request.
func (a *API) ParseCurl(text string) (model.CurlImport, error) {
	req, warnings, err := curl.Parse(text)
	if err != nil {
		return model.CurlImport{}, err
	}
	if req.ID == "" {
		req.ID = idgen.New("req_")
	}
	return model.CurlImport{Request: req, Warnings: warnings}, nil
}

// GenerateCurl writes a cURL command for a request.
func (a *API) GenerateCurl(request model.Request, options model.CurlOptions) (string, error) {
	request = a.resolveRequestAuth(request, options.CollectionID, options.ItemID)
	values := a.store.RequestScope(options.EnvironmentID, options.CollectionID, options.ExactEnvironment)
	scope := vars.Scope{
		File:       options.FileVars,
		Env:        vars.FromKVs(values.EnvironmentVars),
		Collection: vars.FromKVs(values.CollectionVars),
		Globals:    vars.FromKVs(values.Globals),
	}
	follow := values.Settings.FollowRedirects
	if request.Settings.FollowRedirects != nil {
		follow = *request.Settings.FollowRedirects
	}
	verify := values.Settings.VerifyTLS
	if request.Settings.VerifyTLS != nil {
		verify = *request.Settings.VerifyTLS
	}
	return curl.Generate(request, curl.GenerateOptions{
		Scope:    scope,
		Resolve:  options.Resolve,
		Defaults: options.Defaults,
		Shell:    options.Shell,
		Follow:   follow,
		Insecure: !verify,
	})
}

func (a *API) setWindow(win *mygo.Window) {
	a.mu.Lock()
	a.win = win
	a.mu.Unlock()
}

func (a *API) openPath(path string) {
	if !isHTTPPath(path) {
		return
	}
	a.mu.Lock()
	win := a.win
	if win == nil {
		if !slices.Contains(a.pending, path) {
			a.pending = append(a.pending, path)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if openHTTPFileEvent.Emit(win, path) != nil {
		a.mu.Lock()
		if !slices.Contains(a.pending, path) {
			a.pending = append(a.pending, path)
		}
		a.mu.Unlock()
	}
}

func applyTheme(theme string) {
	switch theme {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func historyError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "请求超时"
	}
	return "请求失败。重新发送可查看诊断详情"
}

func diagnosticKind(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	for _, prefix := range []struct{ label, code string }{
		{"无法解析域名", "dns"}, {"连接被拒绝", "connection-refused"}, {"TLS", "tls"},
		{"连接失败", "connection"}, {"URL 协议无效", "scheme"},
	} {
		if strings.HasPrefix(err.Error(), prefix.label) {
			return prefix.code
		}
	}
	return "request"
}

func historyResponse(resp model.Response) *model.Response {
	out := model.CloneResponse(&resp)
	if len(out.Body) > engine.MaxHistoryBody {
		cut := engine.MaxHistoryBody
		for cut > 0 && !utf8.RuneStart(out.Body[cut]) {
			cut--
		}
		out.Body = out.Body[:cut]
		out.Warnings = append(out.Warnings, "历史响应仅保留摘要")
		out.Truncated = true
	}
	if len(out.BodyBase64) > engine.MaxHistoryBody {
		out.BodyBase64 = ""
		out.Truncated = true
	}
	return out
}
