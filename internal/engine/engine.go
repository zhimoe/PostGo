// Package engine sends HTTP requests described by model.Request.
package engine

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"

	"strings"
	"time"
	"unicode/utf8"

	"postgo/internal/model"
	"postgo/internal/query"
	"postgo/internal/vars"
)

const (
	// MaxBody is the most response data PostGo reads.
	MaxBody = 32 << 20
	// MaxHistoryBody is the most body kept with a history entry.
	MaxHistoryBody = 96 << 10
)

// Options are the environment of one send.
type Options struct {
	Settings       model.Settings
	EnvVars        []model.KV
	CollectionVars []model.KV
	FileVars       map[string]string
	Globals        []model.KV
	UserAgent      string
	Jar            http.CookieJar
	SaveResponse   func(io.Reader) (int64, error)
	EventStream    func(model.StreamUpdate) error
}

// Send performs req and returns the response. The context cancels the
// network request.
func Send(ctx context.Context, req model.Request, opts Options) (model.Response, error) {
	scope := vars.Scope{
		File:       opts.FileVars,
		Env:        vars.FromKVs(opts.EnvVars),
		Collection: vars.FromKVs(opts.CollectionVars),
		Globals:    vars.FromKVs(opts.Globals),
	}
	var warnings []string
	addWarning := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		for _, w := range warnings {
			if w == msg {
				return
			}
		}
		warnings = append(warnings, msg)
	}

	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return model.Response{}, errors.New("请求 URL 不能为空")
	}
	resolve := func(value string) string {
		resolved, missing := vars.Resolve(value, scope)
		for _, name := range missing {
			addWarning("变量 {{%s}} 未解析", name)
		}
		return resolved
	}
	rawURL = query.Build(rawURL, req.Params, resolve)
	timeoutMs := req.Settings.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = opts.Settings.TimeoutSec * 1000
	}
	if timeoutMs <= 0 {
		timeoutMs = 30000
	}
	sendCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(time.Duration(timeoutMs)*time.Millisecond, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	networkError := func(err error, verify bool) error {
		if errors.Is(context.Cause(sendCtx), context.DeadlineExceeded) {
			err = context.DeadlineExceeded
		}
		return friendlyError(err, timeoutMs, verify)
	}

	if req.Body.Type == "curl-data" && req.Body.DataInQuery {
		data, err := curlData(sendCtx, req.Body.Data, resolve)
		if err != nil {
			return model.Response{}, err
		}
		rawURL = query.AppendRaw(rawURL, data)
		req.Body.Type = "none"
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return model.Response{}, fmt.Errorf("URL 无效：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return model.Response{}, fmt.Errorf("不支持的协议 %q，只支持 http 和 https", u.Scheme)
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	// Auth that travels in the query string.
	auth := req.Auth
	auth.Username, _ = vars.Resolve(auth.Username, scope)
	auth.Password, _ = vars.Resolve(auth.Password, scope)
	auth.Token, _ = vars.Resolve(auth.Token, scope)
	auth.Key, _ = vars.Resolve(auth.Key, scope)
	auth.Value, _ = vars.Resolve(auth.Value, scope)
	auth.Region, _ = vars.Resolve(auth.Region, scope)
	auth.Service, _ = vars.Resolve(auth.Service, scope)
	if auth.Type == "apikey" && auth.In == "query" && auth.Key != "" {
		rawURL = query.Set(rawURL, auth.Key, auth.Value, false)
	}

	payload, err := buildBody(sendCtx, req.Body, resolve)
	if err != nil {
		return model.Response{}, err
	}
	httpReq, err := http.NewRequestWithContext(sendCtx, method, rawURL, nil)
	if err != nil {
		return model.Response{}, fmt.Errorf("创建请求失败：%w", err)
	}
	body, length, err := payload.open(sendCtx)
	if err != nil {
		return model.Response{}, err
	}
	if body != nil && length == 0 {
		body.Close()
	} else if body != nil {
		defer body.Close()
		httpReq.Body = body
		httpReq.ContentLength = length
		httpReq.GetBody = func() (io.ReadCloser, error) {
			replay, _, err := payload.open(sendCtx)
			return replay, err
		}
	}
	contentType := payload.contentType

	headers := make(http.Header)
	host := ""
	for _, h := range req.Headers {
		if !h.Enabled || strings.TrimSpace(h.Key) == "" {
			continue
		}
		name, _ := vars.Resolve(h.Key, scope)
		value, missing := vars.Resolve(h.Value, scope)
		for _, n := range missing {
			addWarning("变量 {{%s}} 未定义", n)
		}
		switch strings.ToLower(name) {
		case "host":
			host = value
			continue
		case "content-length", "transfer-encoding":
			continue
		case "accept-encoding":
			// Go's transport negotiates and decompresses gzip itself.
			addWarning("Accept-Encoding 由 PostGo 自动管理，已忽略自定义值")
			continue
		}
		headers.Add(name, value)
	}
	if headers.Get("User-Agent") == "" {
		headers.Set("User-Agent", opts.UserAgent)
	}
	if headers.Get("Accept") == "" {
		headers.Set("Accept", "*/*")
	}
	if contentType != "" && (req.Body.Type == "formdata" || headers.Get("Content-Type") == "") {
		headers.Set("Content-Type", contentType)
	}
	switch auth.Type {
	case "basic":
		if headers.Get("Authorization") == "" {
			token := base64.StdEncoding.EncodeToString([]byte(auth.Username + ":" + auth.Password))
			headers.Set("Authorization", "Basic "+token)
		}
	case "bearer":
		if headers.Get("Authorization") == "" {
			token := strings.TrimSpace(auth.Token)
			if token == "" {
				addWarning("Bearer Token 为空")
			}
			headers.Set("Authorization", "Bearer "+token)
		}
	case "apikey":
		if auth.In != "query" && auth.Key != "" && headers.Get(auth.Key) == "" {
			headers.Set(auth.Key, auth.Value)
		}
	}
	httpReq.Header = headers
	if host != "" {
		httpReq.Host = host
	}

	follow := opts.Settings.FollowRedirects
	if req.Settings.FollowRedirects != nil {
		follow = *req.Settings.FollowRedirects
	}
	verify := opts.Settings.VerifyTLS
	if req.Settings.VerifyTLS != nil {
		verify = *req.Settings.VerifyTLS
	}
	baseTransport, err := transportFor(verify, opts.Settings.ProxyURL)
	if err != nil {
		return model.Response{}, err
	}
	var ntlmGuard *atomic.Bool
	if auth.Type == "ntlm" {
		baseTransport, ntlmGuard = ntlmConnection(baseTransport)
		defer baseTransport.CloseIdleConnections()
	}
	transport, release, err := tlsTransport(baseTransport, httpReq.URL, opts.Settings.TLSProfiles)
	if err != nil {
		return model.Response{}, err
	}
	defer release()
	switch auth.Type {
	case "digest":
		transport = digestTransport{transport: transport, origin: httpReq.URL, username: auth.Username, password: auth.Password}
	case "awsv4":
		transport = awsTransport{transport: transport, origin: httpReq.URL, auth: auth}
	case "ntlm":
		transport = ntlmTransport{transport: transport, origin: httpReq.URL, username: auth.Username, password: auth.Password, guard: ntlmGuard}
	}

	jar := opts.Jar
	if req.Settings.NoCookieJar {
		jar = nil
	} else if jar != nil {
		jar = originJar{CookieJar: jar, origin: httpReq.URL}
	}
	client := &http.Client{
		Transport: transport,
		Jar:       jar,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !follow {
				return http.ErrUseLastResponse
			}
			if len(via) >= 10 {
				addWarning("已达重定向上限，显示最后一跳响应")
				return http.ErrUseLastResponse
			}
			if !sameOrigin(r.URL, via[0].URL) {
				for name := range r.Header {
					if model.IsSensitiveName(name) || (auth.Type == "apikey" && strings.EqualFold(name, auth.Key)) {
						r.Header.Del(name)
					}
				}
				r.URL.User = nil
				r.Header.Del("Referer")
				if auth.Type == "apikey" && auth.In == "query" {
					r.URL.RawQuery = query.Remove(r.URL.RawQuery, auth.Key)
				}
			}
			return nil
		},
	}

	started := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		return model.Response{}, networkError(err, verify)
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	result := model.Response{
		Status:      resp.StatusCode,
		StatusText:  statusText(resp),
		Protocol:    resp.Proto,
		Headers:     headerPairs(resp.Header),
		Cookies:     responseCookies(resp),
		ContentType: ct,
		URL:         resp.Request.URL.String(),
		Redirects:   redirectChain(resp),
		Warnings:    warnings,
	}
	if opts.SaveResponse != nil {
		size, err := opts.SaveResponse(resp.Body)
		if err != nil {
			return model.Response{}, networkError(err, verify)
		}
		result.Size = int(size)
		result.DurationMs = time.Since(started).Milliseconds()
		result.ReceivedAt = time.Now()
		return result, nil
	}
	responseType, _, _ := mime.ParseMediaType(ct)
	if opts.EventStream != nil && responseType == "text/event-stream" {
		timer.Stop()
		result.ReceivedAt = time.Now()
		if err := opts.EventStream(model.StreamUpdate{Response: &result}); err != nil {
			return result, err
		}
		result.Body, result.Size, err = readEventStream(resp.Body, func(chunk string) error {
			return opts.EventStream(model.StreamUpdate{Chunk: chunk})
		})
		result.DurationMs = time.Since(started).Milliseconds()
		result.Truncated = result.Size > len(result.Body)
		if result.Truncated {
			addWarning("事件流预览最多保留 256 KiB")
			result.Warnings = warnings
		}
		if err != nil {
			return result, networkError(err, verify)
		}
		return result, nil
	}

	limited := io.LimitReader(resp.Body, MaxBody+1)
	data, readErr := io.ReadAll(limited)
	if readErr != nil {
		return model.Response{}, networkError(readErr, verify)
	}
	truncated := len(data) > MaxBody
	if truncated {
		data = data[:MaxBody]
	}

	isText := textual(ct, data)
	result.Size = len(data)
	result.DurationMs = time.Since(started).Milliseconds()
	result.Truncated = truncated
	result.IsBinary = !isText
	result.ReceivedAt = time.Now()
	if isText {
		result.Body = string(data)
	} else {
		result.BodyBase64 = base64.StdEncoding.EncodeToString(data)
	}
	if truncated {
		addWarning("响应超过 32 MB，已截断")
		result.Warnings = warnings
	}
	return result, nil
}

func buildBody(ctx context.Context, body model.Body, resolve func(string) string) (upload, error) {
	text := func(data, contentType string) upload {
		return upload{segments: []segment{{data: []byte(data)}}, contentType: contentType}
	}
	switch body.Type {
	case "", "none":
		return upload{}, nil
	case "raw":
		return text(resolve(body.Raw), contentTypeForLang(body.Lang)), nil
	case "urlencoded":
		var values []string
		for _, row := range body.URLEncoded {
			if row.Enabled && row.Key != "" {
				values = append(values, url.QueryEscape(resolve(row.Key))+"="+url.QueryEscape(resolve(row.Value)))
			}
		}
		return text(strings.Join(values, "&"), "application/x-www-form-urlencoded"), nil
	case "formdata":
		out := newMultipartUpload()
		for _, row := range body.FormData {
			if row.Enabled && row.Key != "" {
				if err := out.field(resolve(row.Key), resolve(row.Value), row.Kind); err != nil {
					return upload{}, err
				}
			}
		}
		if err := out.writer.Close(); err != nil {
			return upload{}, err
		}
		out.flush()
		return out.upload, nil
	case "binary":
		path := resolve(body.File)
		if strings.TrimSpace(path) == "" {
			return upload{}, errors.New("binary 请求体没有选择文件")
		}
		if body.FileMode == "template" {
			data, err := readTemplateFile(ctx, path)
			return text(resolve(string(data)), "application/octet-stream"), err
		}
		return upload{segments: []segment{{path: path}}, contentType: "application/octet-stream"}, nil
	case "curl-data":
		data, err := curlData(ctx, body.Data, resolve)
		return text(data, "application/x-www-form-urlencoded"), err
	case "graphql":
		data, err := model.GraphQLPayload(body.GraphQL, resolve)
		return text(string(data), "application/json"), err
	}
	return upload{}, fmt.Errorf("未知的 Body 类型 %q", body.Type)
}

func curlData(ctx context.Context, parts []model.DataPart, resolve func(string) string) (string, error) {
	var out []string
	for _, part := range parts {
		value := resolve(part.Text)
		if part.Mode != "" {
			data, err := readTemplateFile(ctx, resolve(part.Path))
			if err != nil {
				return "", err
			}
			switch part.Mode {
			case "data":
				value = strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(string(data))
			case "urlencoded":
				encoded := url.QueryEscape(string(data))
				if value != "" {
					encoded = value + "=" + encoded
				}
				value = encoded
			case "binary":
				value = string(data)
			}
		}
		out = append(out, value)
	}
	return strings.Join(out, "&"), nil
}

func contentTypeForLang(lang string) string {
	switch lang {
	case "json":
		return "application/json"
	case "xml":
		return "application/xml"
	case "html":
		return "text/html"
	case "javascript":
		return "application/javascript"
	case "text":
		return "text/plain"
	}
	return ""
}

var transports struct {
	sync.Mutex
	cache map[transportOptions]*http.Transport
}

type transportOptions struct {
	verify bool
	proxy  string
}

func transportFor(verify bool, proxy string) (*http.Transport, error) {
	key := transportOptions{verify, strings.TrimSpace(proxy)}
	transports.Lock()
	defer transports.Unlock()
	if existing := transports.cache[key]; existing != nil {
		return existing, nil
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: !verify}
	if key.proxy != "" {
		u, err := url.Parse(key.proxy)
		if err != nil {
			return nil, fmt.Errorf("代理地址无效：%w", err)
		}
		transport.Proxy = http.ProxyURL(u)
	}
	if len(transports.cache) >= 8 {
		for old, cached := range transports.cache {
			cached.CloseIdleConnections()
			delete(transports.cache, old)
			break
		}
	}
	if transports.cache == nil {
		transports.cache = make(map[transportOptions]*http.Transport)
	}
	transports.cache[key] = transport
	return transport, nil
}

type originJar struct {
	http.CookieJar
	origin *url.URL
}

func (j originJar) Cookies(u *url.URL) []*http.Cookie {
	if !cookieRedirectAllowed(j.origin, u) {
		return nil
	}
	return j.CookieJar.Cookies(u)
}

func (j originJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if cookieRedirectAllowed(j.origin, u) {
		j.CookieJar.SetCookies(u, cookies)
	}
}

func cookieRedirectAllowed(origin, next *url.URL) bool {
	return sameOrigin(origin, next) ||
		(origin.Scheme == "http" && next.Scheme == "https" &&
			strings.EqualFold(origin.Hostname(), next.Hostname()))
}

func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func statusText(resp *http.Response) string {
	prefix := strconv.Itoa(resp.StatusCode) + " "
	return strings.TrimPrefix(resp.Status, prefix)
}

func headerPairs(h http.Header) []model.HeaderValue {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]model.HeaderValue, 0, len(names))
	for _, name := range names {
		out = append(out, model.HeaderValue{Name: name, Values: h[name]})
	}
	return out
}

func responseCookies(resp *http.Response) []model.Cookie {
	cookies := resp.Cookies()
	out := make([]model.Cookie, 0, len(cookies))
	for _, c := range cookies {
		cookie := model.Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   c.Domain,
			Path:     c.Path,
			Secure:   c.Secure,
			HTTPOnly: c.HttpOnly,
			SameSite: sameSite(c.SameSite),
		}
		if !c.Expires.IsZero() {
			cookie.Expires = c.Expires.UTC().Format(time.RFC3339)
		}
		out = append(out, cookie)
	}
	return out
}

func sameSite(v http.SameSite) string {
	switch v {
	case http.SameSiteStrictMode:
		return "Strict"
	case http.SameSiteLaxMode:
		return "Lax"
	case http.SameSiteNoneMode:
		return "None"
	}
	return ""
}

func redirectChain(resp *http.Response) []string {
	var chain []string
	for r := resp.Request.Response; r != nil; r = r.Request.Response {
		chain = append(chain, r.Request.URL.String())
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func textual(contentType string, body []byte) bool {
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if mimeType != "" {
		if strings.HasPrefix(mimeType, "text/") || mimeType == "image/svg+xml" {
			return true
		}
		switch mimeType {
		case "application/json", "application/xml", "application/javascript",
			"application/x-javascript", "application/ecmascript", "application/x-www-form-urlencoded",
			"application/graphql", "application/yaml", "application/x-yaml", "application/x-ndjson",
			"application/problem+json", "application/ld+json", "application/csv", "application/sql",
			"application/rtf", "application/x-httpd-php":
			return true
		}
		if strings.HasSuffix(mimeType, "+json") || strings.HasSuffix(mimeType, "+xml") ||
			strings.HasSuffix(mimeType, "+yaml") || strings.HasSuffix(mimeType, "+text") {
			return true
		}
		if mimeType != "application/octet-stream" && !strings.HasPrefix(mimeType, "image/") &&
			!strings.HasPrefix(mimeType, "audio/") && !strings.HasPrefix(mimeType, "video/") &&
			!strings.HasPrefix(mimeType, "font/") {
			// Unknown application types are often text.
			return sniffText(body)
		}
		return false
	}
	return sniffText(body)
}

func sniffText(body []byte) bool {
	sample := body
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if !utf8.Valid(sample) {
		return false
	}
	for _, b := range sample {
		if b == 0 {
			return false
		}
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' {
			return false
		}
	}
	return true
}

func timeoutLabel(ms int) string {
	if ms < 1000 {
		return fmt.Sprintf("%d 毫秒", ms)
	}
	seconds := float64(ms) / 1000
	if seconds == float64(int(seconds)) {
		return fmt.Sprintf("%d 秒", int(seconds))
	}
	return fmt.Sprintf("%.1f 秒", seconds)
}

func friendlyError(err error, timeoutMs int, verify bool) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("请求已取消")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return requestTimeout{timeoutMs}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return requestTimeout{timeoutMs}
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "no such host") || strings.Contains(lower, "name resolution"):
		return fmt.Errorf("无法解析域名：%s", msg)
	case strings.Contains(lower, "connection refused"):
		return fmt.Errorf("连接被拒绝：%s", msg)
	case strings.Contains(lower, "certificate") || strings.Contains(lower, "x509"):
		hint := "TLS 证书校验失败"
		if !verify {
			hint = "TLS 握手失败"
		}
		return fmt.Errorf("%s：%s", hint, msg)
	case strings.Contains(lower, "dial tcp"):
		return fmt.Errorf("连接失败：%s", msg)
	case strings.Contains(lower, "unsupported protocol scheme"):
		return fmt.Errorf("URL 协议无效：%s", msg)
	}
	return fmt.Errorf("请求失败：%s", msg)
}

type requestTimeout struct{ milliseconds int }

func (e requestTimeout) Error() string {
	return "请求超时（" + timeoutLabel(e.milliseconds) + "）"
}
func (e requestTimeout) Unwrap() error { return context.DeadlineExceeded }
