package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"postgo/internal/model"
)

func defaultOptions() Options {
	return Options{
		Settings:  model.Settings{TimeoutSec: 5, FollowRedirects: true, VerifyTLS: true},
		UserAgent: "PostGo/test",
		Jar:       NewJar(),
	}
}

func TestSendGET(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/echo" || r.URL.Query().Get("a") != "1" {
			t.Errorf("request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("X-Test") != "yes" || r.Header.Get("User-Agent") != "PostGo/test" || r.Header.Get("Accept") != "*/*" {
			t.Errorf("headers: %v", r.Header)
		}
		w.Header().Set("X-Multi", "one")
		w.Header().Add("X-Multi", "two")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	req := model.Request{
		Method:  "GET",
		URL:     srv.URL + "/echo?a=1",
		Headers: []model.KV{{Key: "X-Test", Value: "yes", Enabled: true}},
	}
	resp, err := Send(context.Background(), req, defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.StatusText != "OK" {
		t.Fatalf("status: %+v", resp)
	}
	if resp.Body != `{"ok":true}` || resp.IsBinary || resp.ContentType != "application/json" {
		t.Fatalf("body: %+v", resp)
	}
	var multi model.HeaderValue
	for _, h := range resp.Headers {
		if h.Name == "X-Multi" {
			multi = h
		}
	}
	if len(multi.Values) != 2 {
		t.Fatalf("multi: %+v", resp.Headers)
	}
	if resp.Size == 0 || resp.DurationMs < 0 || resp.URL != srv.URL+"/echo?a=1" {
		t.Fatalf("meta: %+v", resp)
	}
}

func TestSendVariablesAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/users" {
			t.Errorf("path: %s", r.URL.Path)
		}
		if r.Header.Get("X-Token") != "abc" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers: %v", r.Header)
		}
		if string(body) != `{"name":"Ada"}` {
			t.Errorf("body: %s", body)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	req := model.Request{
		Method:  "POST",
		URL:     "{{base}}/v1/users",
		Headers: []model.KV{{Key: "X-Token", Value: "{{token}}", Enabled: true}},
		Body:    model.Body{Type: "raw", Lang: "json", Raw: `{"name":"{{name}}"}`},
	}
	opts := defaultOptions()
	opts.EnvVars = []model.KV{
		{Key: "base", Value: srv.URL, Enabled: true},
		{Key: "token", Value: "abc", Enabled: true},
		{Key: "name", Value: "Ada", Enabled: true},
	}
	resp, err := Send(context.Background(), req, opts)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != "ok" {
		t.Fatalf("resp: %+v", resp)
	}
}

func TestAuthBasicBearerAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/basic":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "ada" || pass != "pw" {
				t.Errorf("basic: %v %v %v", user, pass, ok)
			}
		case "/bearer":
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Errorf("bearer: %s", r.Header.Get("Authorization"))
			}
		case "/key":
			if r.Header.Get("X-API-Key") != "secret" {
				t.Errorf("apikey header: %v", r.Header)
			}
		case "/query":
			if r.URL.Query().Get("api_key") != "secret" {
				t.Errorf("apikey query: %s", r.URL.RawQuery)
			}
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	opts := defaultOptions()
	cases := []model.Request{
		{Method: "GET", URL: srv.URL + "/basic", Auth: model.Auth{Type: "basic", Username: "ada", Password: "pw"}},
		{Method: "GET", URL: srv.URL + "/bearer", Auth: model.Auth{Type: "bearer", Token: "tok"}},
		{Method: "GET", URL: srv.URL + "/key", Auth: model.Auth{Type: "apikey", Key: "X-API-Key", Value: "secret", In: "header"}},
		{Method: "GET", URL: srv.URL + "/query", Auth: model.Auth{Type: "apikey", Key: "api_key", Value: "secret", In: "query"}},
	}
	for _, req := range cases {
		if _, err := Send(context.Background(), req, opts); err != nil {
			t.Fatalf("%s: %v", req.URL, err)
		}
	}
}

func TestSendForms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/urlencoded":
			_ = r.ParseForm()
			if r.PostForm.Get("a") != "1" || r.PostForm.Get("b") != "two words" {
				t.Errorf("form: %v", r.PostForm)
			}
		case "/multipart":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Errorf("multipart: %v", err)
				return
			}
			if r.FormValue("name") != "PostGo" {
				t.Errorf("field: %q", r.FormValue("name"))
			}
			file, header, err := r.FormFile("upload")
			if err != nil {
				t.Errorf("file: %v", err)
				return
			}
			defer file.Close()
			data, _ := io.ReadAll(file)
			if string(data) != "file-content" || header.Filename != "note.txt" {
				t.Errorf("file: %q %q", data, header.Filename)
			}
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("file-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := defaultOptions()
	_, err := Send(context.Background(), model.Request{
		Method: "POST", URL: srv.URL + "/urlencoded",
		Body: model.Body{Type: "urlencoded", URLEncoded: []model.KV{
			{Key: "a", Value: "1", Enabled: true},
			{Key: "b", Value: "two words", Enabled: true},
			{Key: "c", Value: "off", Enabled: false},
		}},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Send(context.Background(), model.Request{
		Method: "POST", URL: srv.URL + "/multipart",
		Body: model.Body{Type: "formdata", FormData: []model.KV{
			{Key: "name", Value: "PostGo", Enabled: true, Kind: "text"},
			{Key: "upload", Value: file, Enabled: true, Kind: "file"},
		}},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestSendGraphQL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type: %s", r.Header.Get("Content-Type"))
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["query"] != "{ me { id } }" {
			t.Errorf("query: %v", payload)
		}
		vars, _ := payload["variables"].(map[string]any)
		if vars["id"] != float64(1) {
			t.Errorf("variables: %v", payload)
		}
		_, _ = io.WriteString(w, `{"data":{}}`)
	}))
	defer srv.Close()
	_, err := Send(context.Background(), model.Request{
		Method: "POST", URL: srv.URL + "/graphql",
		Body: model.Body{Type: "graphql", GraphQL: model.GraphQLBody{Query: "{ me { id } }", Variables: `{"id":1}`}},
	}, defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
}

func TestRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/end", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "end")
	}))
	defer srv.Close()
	resp, err := Send(context.Background(), model.Request{Method: "GET", URL: srv.URL + "/start"}, defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if resp.URL != srv.URL+"/end" || len(resp.Redirects) != 1 || resp.Redirects[0] != srv.URL+"/start" {
		t.Fatalf("resp: %+v", resp)
	}
	opts := defaultOptions()
	opts.Settings.FollowRedirects = false
	resp, err = Send(context.Background(), model.Request{Method: "GET", URL: srv.URL + "/start"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 302 || len(resp.Redirects) != 0 {
		t.Fatalf("no-follow: %+v", resp)
	}
}

func TestCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/", HttpOnly: true})
			_, _ = io.WriteString(w, "set")
			return
		}
		cookie, err := r.Cookie("sid")
		if err != nil || cookie.Value != "abc" {
			t.Errorf("cookie: %v", err)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	opts := defaultOptions()
	resp, err := Send(context.Background(), model.Request{Method: "GET", URL: srv.URL + "/set"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Cookies) != 1 || resp.Cookies[0].Name != "sid" || !resp.Cookies[0].HTTPOnly {
		t.Fatalf("cookies: %+v", resp.Cookies)
	}
	if _, err := Send(context.Background(), model.Request{Method: "GET", URL: srv.URL + "/check"}, opts); err != nil {
		t.Fatal(err)
	}
}

func TestBinaryResponse(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	resp, err := Send(context.Background(), model.Request{Method: "GET", URL: srv.URL}, defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !resp.IsBinary || resp.Body != "" {
		t.Fatalf("resp: %+v", resp)
	}
	data, err := base64.StdEncoding.DecodeString(resp.BodyBase64)
	if err != nil || string(data) != string(png) {
		t.Fatalf("base64: %v %v", err, data)
	}
}

func TestTimeoutAndCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer srv.Close()
	req := model.Request{Method: "GET", URL: srv.URL, Settings: model.RequestSettings{TimeoutMs: 30}}
	if _, err := Send(context.Background(), req, defaultOptions()); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected timeout, got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Send(ctx, model.Request{Method: "GET", URL: srv.URL}, defaultOptions()); err == nil {
		t.Fatal("expected cancel error")
	}
}

func TestTLSVerify(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "secure")
	}))
	defer srv.Close()
	opts := defaultOptions()
	if _, err := Send(context.Background(), model.Request{Method: "GET", URL: srv.URL}, opts); err == nil {
		t.Fatal("expected certificate error")
	}
	verify := false
	req := model.Request{Method: "GET", URL: srv.URL, Settings: model.RequestSettings{VerifyTLS: &verify}}
	resp, err := Send(context.Background(), req, opts)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != "secure" {
		t.Fatalf("resp: %+v", resp)
	}
}

func TestMissingVariableWarning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	req := model.Request{
		Method: "POST", URL: srv.URL,
		Body: model.Body{Type: "raw", Lang: "text", Raw: "hello {{missing}}"},
	}
	resp, err := Send(context.Background(), req, defaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], "missing") {
		t.Fatalf("warnings: %+v", resp.Warnings)
	}
	if resp.Body != "hello {{missing}}" {
		t.Fatalf("body: %q", resp.Body)
	}
}

func TestGraphQLVariableTemplatesPreserveIntegerPrecision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(w, r.Body)
	}))
	defer server.Close()
	options := defaultOptions()
	options.FileVars = map[string]string{"id": "9007199254740993"}
	request := model.Request{
		Method: "POST", URL: server.URL,
		Body: model.Body{
			Type: "graphql",
			GraphQL: model.GraphQLBody{
				Query:     "query { item(id: {{id}}) { id } }",
				Variables: `{"id":{{id}}}`,
			},
		},
	}
	response, err := Send(t.Context(), request, options)
	if err != nil || !strings.Contains(response.Body, `"variables":{"id":9007199254740993}`) ||
		!strings.Contains(response.Body, "item(id: 9007199254740993)") {
		t.Fatalf("response = %q, error = %v", response.Body, err)
	}
}
