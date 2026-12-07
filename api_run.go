package main

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"postgo/internal/engine"
	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/vars"
)

type runScope struct {
	engine.Options
	environmentID string
	collectionID  string
	itemAuth      map[string]model.Auth
	attachments   *attachmentCache
}

type attachmentCache struct {
	mu    sync.Mutex
	paths map[[2]string]string
	size  int
}

const maxActiveRuns = 64

type runEntry struct {
	scope   runScope
	created time.Time
}

// BeginRun captures settings and variable values for a series of requests.
func (a *API) BeginRun(options model.SendOptions) string {
	scope := a.captureScope(options)
	scope.attachments = &attachmentCache{paths: make(map[[2]string]string)}
	id := idgen.New("run_")
	a.runsMu.Lock()
	defer a.runsMu.Unlock()
	if a.runs == nil {
		a.runs = make(map[string]runEntry)
	}
	for len(a.runs) >= maxActiveRuns {
		var oldestID string
		var oldestTime time.Time
		for k, v := range a.runs {
			if oldestID == "" || v.created.Before(oldestTime) {
				oldestID, oldestTime = k, v.created
			}
		}
		delete(a.runs, oldestID)
	}
	a.runs[id] = runEntry{scope: scope, created: time.Now()}
	return id
}

// EndRun releases the scope once a run completes or is cancelled.
func (a *API) EndRun(id string) {
	a.runsMu.Lock()
	delete(a.runs, id)
	a.runsMu.Unlock()
}

func (a *API) clearRuns() {
	a.runsMu.Lock()
	clear(a.runs)
	a.runsMu.Unlock()
}

func (a *API) captureScope(options model.SendOptions) runScope {
	values := a.store.RequestScopeForRun(options.EnvironmentID, options.CollectionID, options.ExactEnvironment, options.FreezeAuth)
	return runScope{
		Options: engine.Options{
			Settings:       values.Settings,
			EnvVars:        values.EnvironmentVars,
			CollectionVars: values.CollectionVars,
			FileVars:       maps.Clone(options.FileVars),
			Globals:        values.Globals,
			UserAgent:      "PostGo/" + a.version,
			Jar:            a.jar,
		},
		environmentID: values.EnvironmentID,
		collectionID:  options.CollectionID,
		itemAuth:      values.ItemAuth,
	}
}

func (a *API) resolveRun(options model.SendOptions) (runScope, error) {
	if options.RunID == "" {
		return a.captureScope(options), nil
	}
	a.runsMu.Lock()
	entry, exists := a.runs[options.RunID]
	a.runsMu.Unlock()
	if !exists {
		return runScope{}, errors.New("请求运行上下文已失效")
	}
	return entry.scope, nil
}

// AttachmentPaths returns the resolved local paths without opening any files.
func (a *API) AttachmentPaths(request model.Request, options model.SendOptions) ([]string, error) {
	scope, err := a.resolveRun(options)
	if err != nil {
		return nil, err
	}
	_, paths, err := resolveAttachments(request, options.FilePath, scope)
	return paths, err
}

func resolveAttachments(request model.Request, filePath string, scope runScope) (model.Request, []string, error) {
	paths := []string{}
	switch request.Body.Type {
	case "binary", "formdata", "curl-data":
		request = model.CloneRequest(request)
	default:
		return request, paths, nil
	}
	lookup := vars.Scope{
		File: scope.FileVars, Env: vars.FromKVs(scope.EnvVars),
		Collection: vars.FromKVs(scope.CollectionVars), Globals: vars.FromKVs(scope.Globals),
	}
	resolvePath := func(path string) (string, error) {
		resolved, missing := vars.Resolve(path, lookup)
		if len(missing) != 0 {
			return "", fmt.Errorf("请求体文件路径含未解析变量：%s", strings.Join(missing, "、"))
		}
		if strings.TrimSpace(resolved) == "" || resolved == "-" {
			return "", errors.New("请为请求选择本地文件")
		}
		if filePath != "" && !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(filePath), resolved)
		}
		return filepath.Abs(resolved)
	}
	if scope.attachments != nil {
		scope.attachments.mu.Lock()
		defer scope.attachments.mu.Unlock()
	}
	resolve := func(path *string) error {
		key := [2]string{filePath, *path}
		var absolute string
		if scope.attachments != nil {
			absolute = scope.attachments.paths[key]
		}
		if absolute == "" {
			var err error
			absolute, err = resolvePath(*path)
			if err != nil {
				return err
			}
			if scope.attachments != nil {
				size := len(key[0]) + len(key[1]) + len(absolute) + 64
				if scope.attachments.size+size > 1<<20 {
					return errors.New("运行中的附件路径过多")
				}
				scope.attachments.paths[key] = absolute
				scope.attachments.size += size
			}
		}
		*path = absolute
		paths = append(paths, absolute)
		return nil
	}
	switch request.Body.Type {
	case "binary":
		if err := resolve(&request.Body.File); err != nil {
			return request, nil, err
		}
	case "formdata":
		for i, row := range request.Body.FormData {
			if row.Enabled && row.Key != "" && (row.Kind == "file" || row.Kind == "file-text") {
				if err := resolve(&request.Body.FormData[i].Value); err != nil {
					return request, nil, err
				}
			}
		}
	case "curl-data":
		for i, part := range request.Body.Data {
			if part.Mode != "" {
				if err := resolve(&request.Body.Data[i].Path); err != nil {
					return request, nil, err
				}
			}
		}
	}
	return request, paths, nil
}

func (a *API) resolveRequestAuth(request model.Request, collectionID, itemID string) model.Request {
	if request.Auth.Type == "inherit" {
		request.Auth = a.store.EffectiveAuth(request.Auth, collectionID, itemID)
	}
	return request
}

var sessionClosing = mygo.NewEvent[string]("sessionClosing")

// SessionReady enables the close handshake after the page registers its listener.
func (a *API) SessionReady() {
	a.clearRuns()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessionReady = true
}

func (a *API) onWindowClose(event *mygo.CloseEvent) {
	a.mu.Lock()
	win, ready := a.win, a.sessionReady && !a.closeApproved
	a.mu.Unlock()
	if ready && win != nil && sessionClosing.Emit(win, "") == nil {
		event.PreventDefault()
	}
}

// SessionCloseReady closes the window after the last session write settles.
func (a *API) SessionCloseReady() {
	a.mu.Lock()
	a.closeApproved = true
	win := a.win
	a.mu.Unlock()
	if win != nil {
		win.Close()
	}
}
