package postman

import (
	"encoding/json"
	"postgo/internal/model"
	"strings"
	"testing"
	"unicode/utf8"
)

const sampleCollection = `{
  "info": {
    "name": "示例集合",
    "description": "demo",
    "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"
  },
  "auth": {
    "type": "bearer",
    "bearer": [{"key": "token", "value": "collection-token", "type": "string"}]
  },
  "variable": [{"key": "host", "value": "https://example.com"}],
  "item": [
    {
      "name": "用户",
      "item": [
        {
          "name": "创建用户",
          "request": {
            "method": "POST",
            "header": [
              {"key": "Content-Type", "value": "application/json"},
              {"key": "X-Disabled", "value": "no", "disabled": true}
            ],
            "url": {
              "raw": "{{host}}/users?page=1",
              "query": [{"key": "page", "value": "1"}]
            },
            "body": {
              "mode": "raw",
              "raw": "{\"name\":\"Ada\"}",
              "options": {"raw": {"language": "json"}}
            }
          }
        }
      ]
    },
    {
      "name": "登录",
      "request": {
        "method": "POST",
        "auth": {"type": "basic", "basic": [
          {"key": "username", "value": "ada"},
          {"key": "password", "value": "secret"}
        ]},
        "url": "https://example.com/login",
        "body": {"mode": "urlencoded", "urlencoded": [{"key": "a", "value": "1"}, {"key": "b", "value": "2", "disabled": true}]}
      }
    }
  ]
}`

func TestImportCollection(t *testing.T) {
	collections, environments, warnings, err := Import([]byte(sampleCollection))
	if err != nil {
		t.Fatal(err)
	}
	if len(environments) != 0 || len(warnings) != 0 {
		t.Fatalf("envs %v warnings %v", environments, warnings)
	}
	if len(collections) != 1 {
		t.Fatalf("collections: %d", len(collections))
	}
	col := collections[0]
	if col.Name != "示例集合" || len(col.Variables) != 1 || len(col.Items) != 2 {
		t.Fatalf("collection: %+v", col)
	}
	folder := col.Items[0]
	if folder.Kind != "folder" || len(folder.Items) != 1 {
		t.Fatalf("folder: %+v", folder)
	}
	req := folder.Items[0].Request
	if req.Method != "POST" || req.URL != "{{host}}/users?page=1" {
		t.Fatalf("request: %+v", req)
	}
	if req.Auth.Type != "inherit" || col.Auth == nil || col.Auth.Type != "bearer" || col.Auth.Token != "collection-token" {
		t.Fatalf("inherited auth: %+v", req.Auth)
	}
	if len(req.Headers) != 2 || req.Headers[1].Enabled {
		t.Fatalf("headers: %+v", req.Headers)
	}
	if req.Body.Type != "raw" || req.Body.Lang != "json" {
		t.Fatalf("body: %+v", req.Body)
	}
	login := col.Items[1].Request
	if login.Auth.Type != "basic" || login.Auth.Username != "ada" || login.Auth.Password != "secret" {
		t.Fatalf("login auth: %+v", login.Auth)
	}
	if login.Body.Type != "urlencoded" || len(login.Body.URLEncoded) != 2 || login.Body.URLEncoded[1].Enabled {
		t.Fatalf("login body: %+v", login.Body)
	}
}

func TestExportRoundTrip(t *testing.T) {
	collections, _, _, err := Import([]byte(sampleCollection))
	if err != nil {
		t.Fatal(err)
	}
	data, err := ExportCollection(collections[0])
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatal(err)
	}
	info := probe["info"].(map[string]any)
	if !strings.HasSuffix(info["schema"].(string), "v2.1.0/collection.json") {
		t.Fatalf("schema: %v", info["schema"])
	}
	again, _, _, err := Import(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 1 || len(again[0].Items) != 2 {
		t.Fatalf("round trip: %+v", again)
	}
	if again[0].Items[0].Items[0].Request.Body.Raw != `{"name":"Ada"}` {
		t.Fatalf("body: %+v", again[0].Items[0].Items[0].Request.Body)
	}
	if again[0].Items[1].Request.Auth.Type != "basic" {
		t.Fatalf("auth: %+v", again[0].Items[1].Request.Auth)
	}
}

func TestImportEnvironment(t *testing.T) {
	data := `{
      "id": "env-1",
      "name": "开发",
      "_postman_variable_scope": "environment",
      "values": [
        {"key": "host", "value": "http://localhost:8080", "enabled": true},
        {"key": "token", "value": "x", "enabled": false}
      ]
    }`
	collections, environments, _, err := Import([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 0 || len(environments) != 1 {
		t.Fatalf("result: %v %v", collections, environments)
	}
	env := environments[0]
	if env.Name != "开发" || len(env.Variables) != 2 || !env.Variables[0].Enabled || env.Variables[1].Enabled {
		t.Fatalf("env: %+v", env)
	}
	exported, err := ExportEnvironment(env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(exported), `"_postman_variable_scope": "environment"`) {
		t.Fatalf("export:\n%s", exported)
	}
}

func TestImportDump(t *testing.T) {
	data := `{"collections": [` + sampleCollection + `], "environments": [{"name": "e", "values": []}]}`
	collections, environments, _, err := Import([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 1 || len(environments) != 1 {
		t.Fatalf("result: %d %d", len(collections), len(environments))
	}
	if environments[0].Name != "e" {
		t.Fatalf("env: %+v", environments[0])
	}
}

func TestImportStringRequest(t *testing.T) {
	data := `{"info":{"name":"字符串请求"},"item":[{"name":"简单","request":"https://example.com/health"}]}`
	collections, _, _, err := Import([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	req := collections[0].Items[0].Request
	if req == nil || req.URL != "https://example.com/health" || req.Method != "GET" {
		t.Fatalf("request: %+v", req)
	}
}

func TestImportGarbage(t *testing.T) {
	if _, _, _, err := Import([]byte(`{"hello": 1}`)); err == nil {
		t.Fatal("expected error")
	}
	if _, _, _, err := Import([]byte(`not json`)); err == nil {
		t.Fatal("expected error")
	}
}

func TestFolderAuthAndEmptyFolderRoundTrip(t *testing.T) {
	data := []byte(`{"info":{"name":"Review"},"auth":{"type":"bearer","bearer":[{"key":"token","value":"fixture"}]},"item":[{"name":"Public","auth":{"type":"noauth"},"item":[{"name":"GET","request":"https://example.test/"}]},{"name":"Empty","item":[]}]}`)
	for range 2 {
		collections, _, warnings, err := Import(data)
		if err != nil || len(warnings) > 0 {
			t.Fatalf("import: %v %v", err, warnings)
		}
		col := &collections[0]
		if len(col.Items) != 2 || col.Items[1].Kind != "folder" {
			t.Fatalf("folders: %#v", col.Items)
		}
		public := col.Items[0].Items[0]
		if auth := model.EffectiveAuth(public.Request.Auth, col, public.ID); auth.Type != "none" {
			t.Fatalf("effective auth = %q", auth.Type)
		}
		data, err = ExportCollection(*col)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzPostmanFolderAuthorizationAndSecretVariable(f *testing.F) {
	f.Add("typed fixture", uint8(1))
	f.Add("跨层", uint8(4))
	f.Fuzz(func(t *testing.T, value string, depth uint8) {
		if len(value) > 2000 || !utf8.ValidString(value) {
			t.Skip()
		}
		base := model.Auth{Type: "awsv4", Username: "access", Password: value, Region: "region", Service: "example"}
		noAuth := model.Auth{Type: "none"}
		url := "https://example.invalid/"
		root := model.Item{ID: "root", Name: "Public", Kind: "folder", Auth: &noAuth}
		cursor := &root
		for range 1 + depth%8 {
			cursor.Items = []model.Item{{Name: "Subfolder", Kind: "folder"}}
			cursor = &cursor.Items[0]
		}
		cursor.Items = []model.Item{{Name: "Request", Kind: "request",
			Request: &model.Request{Method: "GET", URL: url, Auth: model.Auth{Type: "inherit"}}}}
		collection := model.Collection{Name: "Test", Auth: &base,
			Items:     []model.Item{root, {Name: "Empty", Kind: "folder"}},
			Variables: []model.KV{{Key: "token", Value: value, Enabled: true, Secret: true}}}
		raw, err := ExportCollection(collection)
		if err != nil {
			t.Fatal(err)
		}
		result, _, warnings, err := Import(raw)
		if err != nil || len(warnings) != 0 || len(result) != 1 {
			t.Fatalf("Postman round trip failed: %v, warnings = %v", err, warnings)
		}
		got := &result[0]
		if got.Auth == nil || *got.Auth != base || len(got.Items) != 2 || got.Items[1].Kind != "folder" ||
			len(got.Items[1].Items) != 0 || len(got.Variables) != 1 ||
			!got.Variables[0].Secret || got.Variables[0].Value != value {
			t.Fatalf("collection data changed: %+v", got)
		}
		item := got.Items[0]
		for len(item.Items) > 0 {
			item = item.Items[0]
		}
		if item.Request == nil || model.EffectiveAuth(item.Request.Auth, got, item.ID).Type != "none" {
			t.Fatalf("descendant lost no-auth override: %+v", item)
		}
	})
}

func FuzzPostmanSchemaVariantsAndRoundTrip(f *testing.F) {
	f.Add("CORP", "alice@corp.local", "header docs")
	f.Add("DOM", "bob", "中文说明")
	f.Fuzz(func(t *testing.T, domain, user, desc string) {
		if domain == "" || user == "" || strings.ContainsAny(domain+user+desc, "\\\"\r\n") || !utf8.ValidString(domain+user+desc) {
			return
		}
		// 1. Object description on kv + string host/path in url object
		raw := []byte(`{"info":{"name":"Variants"},"item":[{"name":"R","request":{"method":"GET","url":{"protocol":"https","host":"api.test","path":"v1/items"},"header":[{"key":"X-A","value":"1","description":{"content":"` + desc + `"}}]}}` + `]}`)
		cols, _, _, err := Import(raw)
		if err != nil || len(cols) != 1 || len(cols[0].Items) != 1 {
			t.Fatalf("schema variant import failed: %v", err)
		}
		if cols[0].Items[0].Request.Headers[0].Description != desc {
			t.Fatalf("object kv description = %q, want %q", cols[0].Items[0].Request.Headers[0].Description, desc)
		}
		// 2. Empty dump returns error
		if _, _, _, err := Import([]byte(`{"collections":[],"environments":[]}`)); err == nil {
			t.Fatal("empty Postman dump should return error")
		}
		// 3. NTLM DOMAIN\user@corp round-trips without losing domain
		col := model.Collection{
			Name: "NTLM",
			Items: []model.Item{{
				Name: "Req", Kind: "request",
				Request: &model.Request{
					Method: "GET", URL: "https://example.test",
					Auth: model.Auth{Type: "ntlm", Username: domain + `\` + user, Password: "pw"},
				},
			}},
		}
		exported, err := ExportCollection(col)
		if err != nil {
			t.Fatal(err)
		}
		reimported, _, _, err := Import(exported)
		if err != nil || reimported[0].Items[0].Request.Auth.Username != domain+`\`+user {
			t.Fatalf("NTLM roundtrip username = %q, want %q (err=%v)", reimported[0].Items[0].Request.Auth.Username, domain+`\`+user, err)
		}
	})
}
