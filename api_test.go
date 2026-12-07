package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"postgo/internal/engine"
	"postgo/internal/model"
	"postgo/internal/store"
)

func newTestAPI(t *testing.T) *API {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return newAPI(st, "test", engine.NewJar())
}

func TestCollectionAndRequestCRUD(t *testing.T) {
	api := newTestAPI(t)
	col, err := api.CreateCollection("测试集合")
	if err != nil {
		t.Fatal(err)
	}
	if col.Name != "测试集合" {
		t.Fatalf("collection: %+v", col)
	}
	folder, err := api.CreateFolder(col.ID, "", "文件夹 A")
	if err != nil {
		t.Fatal(err)
	}
	req := model.Request{
		Name:    "创建",
		Method:  "POST",
		URL:     "https://example.com/users",
		Params:  []model.KV{{Key: "page", Value: "1", Enabled: true}},
		Headers: []model.KV{{Key: "Accept", Value: "application/json", Enabled: true}},
		Body:    model.Body{Type: "raw", Lang: "json", Raw: `{"name":"Ada"}`},
	}
	created, err := api.CreateRequest(col.ID, folder.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	if created.ItemID == "" || created.Request.ID == "" {
		t.Fatalf("created: %+v", created)
	}
	created.Request.Name = "创建用户"
	created.Request.URL = "https://example.com/v2/users"
	if err := api.UpdateRequest(col.ID, created.ItemID, created.Request); err != nil {
		t.Fatal(err)
	}
	collections := api.Collections()
	target := store.FindCollection(&model.Workspace{Collections: collections}, col.ID)
	if target == nil {
		t.Fatal("collection missing")
	}
	item := store.FindItem(target.Items, created.ItemID)
	if item == nil || item.Request == nil || item.Request.Name != "创建用户" || item.Request.URL != "https://example.com/v2/users" {
		t.Fatalf("updated item: %+v", item)
	}
	dup, err := api.DuplicateItem(col.ID, created.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if dup.ID == created.ItemID || !strings.Contains(dup.Name, "副本") {
		t.Fatalf("duplicate: %+v", dup)
	}
	if err := api.MoveItem(col.ID, created.ItemID, col.ID, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := api.MoveItem(col.ID, folder.ID, col.ID, folder.ID, -1); err == nil {
		t.Fatal("moving a folder into itself should fail")
	}
	if err := api.RenameItem(col.ID, folder.ID, "新文件夹"); err != nil {
		t.Fatal(err)
	}
	if err := api.DeleteItem(col.ID, dup.ID); err != nil {
		t.Fatal(err)
	}
	collections = api.Collections()
	target = store.FindCollection(&model.Workspace{Collections: collections}, col.ID)
	if target == nil || len(target.Items) != 2 {
		t.Fatalf("items: %+v", target)
	}
}

func TestSendAndHistory(t *testing.T) {
	api := newTestAPI(t)
	var gotQuery, gotHeader, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotHeader = r.Header.Get("X-Token")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	col, err := api.CreateCollection("发送测试")
	if err != nil {
		t.Fatal(err)
	}
	col.Variables = []model.KV{{Key: "token", Value: "from-collection", Enabled: true}}
	if _, err := api.UpdateCollection(col); err != nil {
		t.Fatal(err)
	}
	env, err := api.SaveEnvironment(model.Environment{
		Name:      "本地",
		Variables: []model.KV{{Key: "base", Value: srv.URL, Enabled: true}, {Key: "name", Value: "Ada", Enabled: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := api.CreateRequest(col.ID, "", model.Request{
		Name:    "请求",
		Method:  "POST",
		URL:     "{{base}}/echo",
		Params:  []model.KV{{Key: "q", Value: "1", Enabled: true}},
		Headers: []model.KV{{Key: "X-Token", Value: "{{token}}", Enabled: true}},
		Body:    model.Body{Type: "raw", Lang: "json", Raw: `{"name":"{{name}}"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := api.Send(context.Background(), created.Request, model.SendOptions{
		EnvironmentID: env.ID,
		CollectionID:  col.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || resp.Body != `{"ok":true}` {
		t.Fatalf("response: %+v", resp)
	}
	if gotQuery != "q=1" {
		t.Fatalf("query: %q", gotQuery)
	}
	if gotHeader != "from-collection" {
		t.Fatalf("header: %q", gotHeader)
	}
	if gotBody != `{"name":"Ada"}` {
		t.Fatalf("body: %q", gotBody)
	}
	page, err := api.HistoryPage(0, "")
	if err != nil {
		t.Fatal(err)
	}
	history := page.Entries
	if len(history) != 1 || history[0].Response == nil || history[0].Response.Status != 200 {
		t.Fatalf("history: %+v", history)
	}
	if err := api.DeleteHistory(history[0].ID); err != nil {
		t.Fatal(err)
	}
	if page, err := api.HistoryPage(0, ""); err != nil || page.Total != 0 {
		t.Fatalf("history not deleted: %+v %v", page, err)
	}
}

func TestEnvironmentsAndGlobals(t *testing.T) {
	api := newTestAPI(t)
	env, err := api.SaveEnvironment(model.Environment{
		Name:      "开发",
		Variables: []model.KV{{Key: "host", Value: "http://localhost", Enabled: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := api.EnvironmentData()
	if len(data.Environments) != 2 || data.Active == "" {
		t.Fatalf("data: %+v", data)
	}
	if err := api.SetActiveEnvironment(env.ID); err != nil {
		t.Fatal(err)
	}
	if api.EnvironmentData().Active != env.ID {
		t.Fatal("active environment not set")
	}
	if err := api.SaveGlobals([]model.KV{{Key: "g", Value: "1", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if len(api.EnvironmentData().Globals) != 1 {
		t.Fatal("globals not saved")
	}
	if err := api.DeleteEnvironment(env.ID); err != nil {
		t.Fatal(err)
	}
	if api.EnvironmentData().Active == env.ID {
		t.Fatal("active environment should be cleared")
	}
}

func TestCurlAndPostmanWrappers(t *testing.T) {
	api := newTestAPI(t)
	imported, err := api.ParseCurl(`curl 'https://example.com/users?page=2' -H 'Accept: application/json' -X GET`)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Request.Method != "GET" || len(imported.Request.Params) != 1 {
		t.Fatalf("curl: %+v", imported)
	}
	cmd, err := api.GenerateCurl(imported.Request, model.CurlOptions{Shell: "bash"})
	if err != nil || !strings.Contains(cmd, "https://example.com/users") {
		t.Fatalf("generate: %q %v", cmd, err)
	}
	postmanJSON := `{"info":{"name":"导入","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":[{"name":"请求","request":{"method":"GET","url":"https://example.com"}}]}`
	result, err := api.ImportPostmanText(postmanJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Collections) != 1 || len(api.Collections()) != 2 {
		t.Fatalf("import: %+v", result)
	}
	exported, err := api.ExportCollectionPostman(result.Collections[0].ID)
	if err != nil || !strings.Contains(exported, "v2.1.0") {
		t.Fatalf("export: %v %s", err, exported)
	}
	httpText, err := api.ExportCollectionHTTP(result.Collections[0].ID)
	if err != nil || !strings.Contains(httpText, "GET https://example.com") {
		t.Fatalf("http export: %v %s", err, httpText)
	}
	itemHTTP, err := api.ExportItemHTTP(result.Collections[0].ID, result.Collections[0].Items[0].ID)
	if err != nil || !strings.Contains(itemHTTP, "### 请求") {
		t.Fatalf("item http export: %v %s", err, itemHTTP)
	}
}

func TestImportHTTPFileVariables(t *testing.T) {
	api := newTestAPI(t)
	col, err := api.CreateCollection("HTTP 导入")
	if err != nil {
		t.Fatal(err)
	}
	folder, err := api.ImportHTTPToCollection(col.ID, "", model.HTTPFile{
		Name:      "demo.http",
		Variables: []model.KV{{Key: "host", Value: "https://example.com", Enabled: true}},
		Requests: []model.HTTPRequest{{
			Name:   "健康检查",
			Method: "GET",
			URL:    "{{host}}/health",
			Request: model.Request{
				Name: "健康检查", Method: "GET", URL: "{{host}}/health",
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if folder.Kind != "folder" || len(folder.Items) != 1 {
		t.Fatalf("folder: %+v", folder)
	}
	collections := api.Collections()
	target := store.FindCollection(&model.Workspace{Collections: collections}, col.ID)
	if target == nil || len(target.Variables) != 1 || target.Variables[0].Key != "host" {
		t.Fatalf("variables: %+v", target)
	}
}

func TestSessionsAndCookies(t *testing.T) {
	api := newTestAPI(t)
	if err := api.UpdateSession(store.SessionDelta{Layout: "{}"}); err != nil {
		t.Fatal(err)
	}
	session, err := api.LoadSession()
	if err != nil || session != `{"tabs":[]}` {
		t.Fatalf("session: %q %v", session, err)
	}
	cookies, err := api.ListCookies("https://example.com")
	if err != nil || len(cookies) != 0 {
		t.Fatalf("cookies: %v %v", cookies, err)
	}
	if err := api.ClearCookies(); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPFileSaveProtectsExternalChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.http")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeHTTPDocument(path, []byte("saved"), fileRevision([]byte("original"))); err != nil {
		t.Fatal(err)
	}
	if err := writeHTTPDocument(path, []byte("stale"), fileRevision([]byte("original"))); err == nil {
		t.Fatal("stale save accepted")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "saved" {
		t.Fatalf("file = %q, error = %v", got, err)
	}
}

func TestAttachmentApprovalAndHistoryContext(t *testing.T) {
	api := newTestAPI(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(w, r.Body)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "body.bin")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := model.Request{
		URL: "{{target}}/upload", Method: "POST",
		Body: model.Body{Type: "binary", File: path},
	}
	options := model.SendOptions{FileVars: map[string]string{"target": server.URL}, Source: "http", SourceTabID: "tab1", ExactEnvironment: true}
	options.RunID = api.BeginRun(options)
	defer api.EndRun(options.RunID)
	paths, err := api.AttachmentPaths(request, options)
	if err != nil || len(paths) != 1 || paths[0] != path {
		t.Fatalf("attachments = %v, error = %v", paths, err)
	}
	if _, err := api.Send(t.Context(), request, options); err == nil {
		t.Fatal("attachment sent without approval")
	}
	options.ApprovedFiles = paths
	response, err := api.Send(t.Context(), request, options)
	if err != nil || response.Body != "fixture" {
		t.Fatalf("send: response = %+v, error = %v", response, err)
	}
	page, err := api.HistoryPage(0, "")
	if err != nil || page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("history page = %+v, error = %v", page, err)
	}
	entry, err := api.HistoryEntry(page.Entries[0].ID)
	if err != nil || !entry.HasScope || entry.SourceTabID != "tab1" || entry.Request.URL != request.URL {
		t.Fatalf("history = %+v, error = %v", entry, err)
	}
	if bytes.Contains([]byte(entry.Request.URL), []byte(server.URL)) {
		t.Fatal("history retained a resolved file variable")
	}
}

func TestFailedHTTPImportDoesNotAddVariables(t *testing.T) {
	api := newTestAPI(t)
	col, err := api.CreateCollection("review")
	if err != nil {
		t.Fatal(err)
	}
	file := api.ParseHTTPText("@target = https://example.test\n\nGET {{target}}/", "")
	if _, err := api.ImportHTTPToCollection(col.ID, "missing-folder", file); err == nil {
		t.Fatal("expected invalid destination error")
	}
	for _, saved := range api.Collections() {
		if saved.ID == col.ID && len(saved.Variables) != 0 {
			t.Fatalf("failed import added variables: %v", saved.Variables)
		}
	}
}
