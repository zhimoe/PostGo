package httpfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"postgo/internal/model"
)

const sample = `@host = https://api.example.com
@token = secret

### 登录
# @name login
# @timeout 5000
POST {{host}}/login
Content-Type: application/json
X-Trace: abc

{"user":"ada","pass":"x"}

> {%
  client.test("ok", function () {});
%}

### 带查询参数
# @no-redirect
GET {{host}}/users
  ?page=2
  &size=10
Authorization: Bearer {{token}}
Accept: application/json
`

func TestParse(t *testing.T) {
	file := Parse(sample, "/tmp/api.http")
	if len(file.Errors) != 0 {
		t.Fatalf("errors: %v", file.Errors)
	}
	if len(file.Requests) != 2 {
		t.Fatalf("requests: %d", len(file.Requests))
	}
	first := file.Requests[0]
	if first.Name != "login" || first.Method != "POST" {
		t.Fatalf("first: %+v", first)
	}
	if first.Request.Settings.TimeoutMs != 5000 {
		t.Fatalf("timeout: %d", first.Request.Settings.TimeoutMs)
	}
	if !first.HasScript {
		t.Fatal("expected response script")
	}
	if first.Request.Body.Type != "raw" || first.Request.Body.Lang != "json" {
		t.Fatalf("body: %+v", first.Request.Body)
	}
	if !strings.Contains(first.Request.Body.Raw, `"ada"`) {
		t.Fatalf("raw: %q", first.Request.Body.Raw)
	}
	if headerValue(first.Request.Headers, "X-Trace") != "abc" {
		t.Fatalf("headers: %+v", first.Request.Headers)
	}
	second := file.Requests[1]
	if second.Request.URL != "{{host}}/users?page=2&size=10" {
		t.Fatalf("url: %s", second.Request.URL)
	}
	if second.Request.Settings.FollowRedirects == nil || *second.Request.Settings.FollowRedirects {
		t.Fatal("expected @no-redirect")
	}
	if len(second.Request.Params) != 2 {
		t.Fatalf("params: %+v", second.Request.Params)
	}
	if file.FileVars["host"] != "https://api.example.com" || file.FileVars["token"] != "secret" {
		t.Fatalf("vars: %+v", file.FileVars)
	}
}

func TestParseBodyFile(t *testing.T) {
	dir := t.TempDir()
	body := filepath.Join(dir, "body.json")
	if err := os.WriteFile(body, []byte(`{"from":"file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "request.http")
	content := "POST https://example.com\nContent-Type: application/json\n\n< " + body + "\n"
	file := Parse(content, path)
	if len(file.Requests) != 1 {
		t.Fatalf("requests: %+v", file)
	}
	got := file.Requests[0].Request.Body
	if got.Type != "binary" || got.File != body || got.Raw != "" {
		t.Fatalf("body: %+v", got)
	}
}

func TestParseMethodlessAndNoRequests(t *testing.T) {
	file := Parse("https://example.com/health\n", "")
	if len(file.Requests) != 1 || file.Requests[0].Method != "GET" {
		t.Fatalf("requests: %+v", file)
	}
	empty := Parse("# just a comment\n", "")
	if len(empty.Requests) != 0 || len(empty.Errors) == 0 {
		t.Fatalf("empty: %+v", empty)
	}
}

func TestGenerateRoundTrip(t *testing.T) {
	col := model.Collection{
		Name: "示例",
		Variables: []model.KV{
			{Key: "host", Value: "https://example.com", Enabled: true},
		},
		Items: []model.Item{
			{
				Kind: "folder", Name: "用户",
				Items: []model.Item{
					{
						Kind: "request", Name: "创建",
						Request: &model.Request{
							Name: "创建", Method: "POST", URL: "{{host}}/users",
							Params:  []model.KV{{Key: "page", Value: "1", Enabled: true}},
							Headers: []model.KV{{Key: "Content-Type", Value: "application/json", Enabled: true}},
							Body:    model.Body{Type: "raw", Lang: "json", Raw: `{"name":"Ada"}`},
							Auth:    model.Auth{Type: "bearer", Token: "t"},
						},
					},
				},
			},
			{
				Kind: "request", Name: "健康检查",
				Request: &model.Request{Name: "健康检查", Method: "GET", URL: "{{host}}/health"},
			},
		},
	}
	text := Generate(col)
	parsed := Parse(text, "demo.http")
	if len(parsed.Requests) != 2 {
		t.Fatalf("requests: %d\n%s", len(parsed.Requests), text)
	}
	if parsed.FileVars["host"] != "https://example.com" {
		t.Fatalf("vars: %+v\n%s", parsed.FileVars, text)
	}
	if !strings.Contains(parsed.Requests[0].Request.URL, "page=1") {
		t.Fatalf("url: %s\n%s", parsed.Requests[0].Request.URL, text)
	}
	if parsed.Requests[0].Method != "POST" || !strings.Contains(parsed.Requests[0].Request.Body.Raw, "Ada") {
		t.Fatalf("first: %+v\n%s", parsed.Requests[0], text)
	}
	if headerValue(parsed.Requests[0].Request.Headers, "Authorization") != "Bearer t" {
		// .http files have no auth object, so export writes a header.
		t.Fatalf("authorization header: %+v", parsed.Requests[0].Request.Headers)
	}
}

func TestInlineXMLAndDeferredAttachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.http")
	file := Parse("POST https://example.test/\nContent-Type: application/xml\n\n<root>hi</root>", path)
	if len(file.Errors) != 0 || file.Requests[0].Request.Body.Raw != "<root>hi</root>" {
		t.Fatalf("inline XML: %+v", file)
	}
	file = Parse("POST https://example.test/\n\n< missing.txt", path)
	body := file.Requests[0].Request.Body
	if len(file.Errors) != 0 || body.Type != "binary" || filepath.Base(body.File) != "missing.txt" {
		t.Fatalf("file reference: %+v", file)
	}
}

func TestMultipartExportPreservesReferencesWithoutReading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-on-disk.txt")
	request := model.Request{
		Method: "POST", URL: "https://example.test/",
		Body: model.Body{Type: "formdata", FormData: []model.KV{
			{Key: "note", Value: "sample", Enabled: true},
			{Key: "file", Value: path, Enabled: true, Kind: "file"},
		}},
	}
	text := Generate(model.Collection{Items: []model.Item{{Name: "upload", Kind: "request", Request: &request}}})
	file := Parse(text, "")
	if len(file.Errors) != 0 || len(file.Requests) != 1 {
		t.Fatalf("round trip errors = %v, text = %s", file.Errors, text)
	}
	body := file.Requests[0].Request.Body
	if body.Type != "formdata" || len(body.FormData) != 2 || body.FormData[1].Value != path || body.FormData[1].Kind != "file" {
		t.Fatalf("body = %#v", body)
	}
}
