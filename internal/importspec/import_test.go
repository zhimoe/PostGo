package importspec

import (
	"encoding/base64"
	json "encoding/json/v2"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"postgo/internal/model"
)

func TestInsomniaV4PreservesFoldersEnvironmentAndAuthentication(t *testing.T) {
	document := []byte(`{
	  "_type":"export", "__export_format":4,
	  "resources":[
	    {"_id":"req","_type":"request","parentId":"folder","name":"Upload","method":"POST",
	     "url":"{{ _.target.url }}/upload",
	     "headers":[{"name":"X-Disabled","value":"hidden","disabled":true}],
	     "body":{"mimeType":"multipart/form-data","params":[{"name":"asset","type":"file","fileName":"example.bin"}]}},
	    {"_id":"workspace","_type":"workspace","name":"Insomnia project"},
	    {"_id":"folder","_type":"request_group","parentId":"workspace","name":"Nested",
	     "authentication":{"type":"bearer","token":"{{ _.authToken }}"}},
	    {"_id":"empty","_type":"request_group","parentId":"workspace","name":"Empty"},
	    {"_id":"base","_type":"environment","parentId":"workspace","name":"Base",
	     "data":{"target":{"url":"https://example.invalid"},"authToken":"example","count":9007199254740993}},
	    {"_id":"override","_type":"environment","parentId":"base","name":"Staging","data":{"authToken":"stage"}}
	  ]}`)
	collections, envs, warnings, err := Insomnia(document)
	if err != nil || len(warnings) != 0 || len(collections) != 1 || len(envs) != 2 {
		t.Fatalf("insomnia import = %v, %v, %v, %v", collections, envs, warnings, err)
	}
	collection := collections[0]
	if len(collection.Items) != 2 || collection.Items[1].Kind != "folder" || len(collection.Items[1].Items) != 0 {
		t.Fatalf("folder hierarchy = %+v", collection.Items)
	}
	item := collection.Items[0].Items[0]
	request := item.Request
	auth := model.EffectiveAuth(request.Auth, &collection, item.ID)
	if request.URL != "{{target.url}}/upload" || auth.Token != "{{authToken}}" ||
		request.Headers[0].Enabled || request.Body.FormData[0].Kind != "file" ||
		request.Body.FormData[0].Value != "example.bin" {
		t.Fatalf("request = %+v, inherited auth = %+v", request, auth)
	}
	for _, kv := range envs[1].Variables {
		switch kv.Key {
		case "target.url":
			if kv.Value != "https://example.invalid" {
				t.Fatal("nested env lost inherited URL")
			}
		case "authToken":
			if kv.Value != "stage" {
				t.Fatal("nested env lost override")
			}
		case "count":
			if kv.Value != "9007199254740993" {
				t.Fatal("env value lost precision")
			}
		}
	}
}

func FuzzOpenAPIExportOmitsCredentialsAndPreservesParameterBoundaries(f *testing.F) {
	f.Add("cookie", "tag&second")
	f.Add("secret:JSON", "中文")
	f.Fuzz(func(t *testing.T, input, tag string) {
		if len(input)+len(tag) > 500 || !utf8.ValidString(tag) {
			t.Skip()
		}
		secret := "postgo-secret-" + base64.RawURLEncoding.EncodeToString([]byte(input))
		if strings.Contains(tag, secret) {
			t.Skip()
		}
		address := "https://" + url.UserPassword("user", secret).String() + "@example.invalid/items/{{id}}?tag=first&tag=" +
			url.QueryEscape(tag) + "&session_token=" + url.QueryEscape(secret)
		r := model.Request{URL: address, Method: "POST",
			Auth:    model.Auth{Type: "apikey", Key: "X-Private", In: "header", Value: secret},
			Headers: []model.KV{{Key: "Cookie", Value: "key=" + secret, Enabled: true}},
			Body:    model.Body{Type: "raw", Lang: "json", Raw: `{"password":"` + secret + `","count":9007199254740993}`}}
		c := model.Collection{Name: "fuzz API", Items: []model.Item{{ID: "req", Kind: "request", Name: "Store", Request: &r}}}
		result, err := ExportOpenAPI(c)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Warnings) != 0 || strings.Contains(result.Content, secret) ||
			!strings.Contains(result.Content, "9007199254740993") {
			t.Fatalf("credential leaked or precision changed: %s (warnings %v)", result.Content, result.Warnings)
		}
		imported, _, err := OpenAPI([]byte(result.Content))
		if err != nil || len(imported.Items) != 1 {
			t.Fatalf("cannot reimport export: %s: %v", result.Content, err)
		}
		got := imported.Items[0].Request
		if !strings.HasSuffix(got.URL, "/items/{{path_id}}") || got.Auth.Key != "X-Private" ||
			len(got.Params) != 3 || got.Params[0].Value != "first" || got.Params[1].Value != tag {
			t.Fatalf("round trip changed path, auth or repeated query: %+v", got)
		}
	})
}

func TestOpenAPIImportsYAMLWithLocalReferences(t *testing.T) {
	document := []byte(`
openapi: 3.1.0
info:
  title: Team API
servers:
  - url: https://{host}/api
    variables:
      host:
        default: example.test
paths:
  /widgets/{id}:
    parameters:
      - $ref: '#/components/parameters/ID'
    post:
      summary: Save widget
      requestBody:
        content:
          application/json:
            example: {title: Widget, count: 9007199254740993}
      parameters:
        - name: dry
          in: query
          example: true
      security:
        - apiKey: []
components:
  parameters:
    ID: {in: path, name: id, required: true, example: "one/two"}
  securitySchemes:
    apiKey: {type: apiKey, in: header, name: X-Widget-Key}
`)
	collection, warnings, err := OpenAPI(document)
	if err != nil || len(warnings) != 0 || len(collection.Items) != 1 {
		t.Fatalf("openapi = %+v, warnings = %v, error = %v", collection, warnings, err)
	}
	r := collection.Items[0].Request
	if r.URL != "https://example.test/api/widgets/{{path_id}}" ||
		r.Params[0].Key != "dry" || r.Params[0].Value != "true" ||
		r.Auth.Key != "X-Widget-Key" || r.Auth.Value != "{{apiKey}}" ||
		!strings.Contains(r.Body.Raw, "9007199254740993") ||
		collection.Variables[0].Value != "one%2Ftwo" || collection.Variables[1].Enabled {
		t.Fatalf("incorrect OpenAPI translation: %+v, variables = %+v", r, collection.Variables)
	}
}

func TestSwaggerRelativeUsesExplicitBaseVariable(t *testing.T) {
	collection, warnings, err := OpenAPI([]byte(`{
		"swagger":"2.0","basePath":"/v1","paths":{"/ready":{"get":{}}}} `))
	if err != nil || len(warnings) != 1 || len(collection.Items) != 1 ||
		len(collection.Variables) != 1 || collection.Variables[0].Key == "baseUrl" ||
		collection.Items[0].Request.URL != "{{"+collection.Variables[0].Key+"}}/v1/ready" || collection.Variables[0].Enabled {
		t.Fatalf("relative Swagger = %+v, warnings = %v, error = %v", collection, warnings, err)
	}
}

func FuzzHARPreservesRequests(f *testing.F) {
	f.Add("hello&world", "one", "two")
	f.Add("路径", "A/B+C", "")
	f.Fuzz(func(t *testing.T, path, first, second string) {
		if len(path)+len(first)+len(second) > 1000 {
			t.Skip()
		}
		address := "https://example.test/" + url.PathEscape(path) +
			"?a=" + url.QueryEscape(first) + "&a=" + url.QueryEscape(second)
		doc := map[string]any{"log": map[string]any{"entries": []any{
			map[string]any{"request": map[string]any{
				"method": "POST", "url": address, "postData": map[string]string{"mimeType": "text/plain", "text": first},
			}},
		}}}
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Skip()
		}
		collection, warnings, err := HAR(raw)
		if err != nil || len(warnings) != 0 || len(collection.Items) != 1 {
			t.Fatalf("HAR = %+v, warnings = %v, error = %v", collection, warnings, err)
		}
		request := collection.Items[0].Request
		if request.URL != address || len(request.Params) != 2 ||
			request.Params[0].Value != first || request.Params[1].Value != second || request.Body.Raw != first {
			t.Fatalf("changed URL, query repetitions or body: %+v", request)
		}
	})
}

func FuzzOpenAPIDepthAndAuth(f *testing.F) {
	f.Add(300, "Bearer")
	f.Add(10, "Basic")
	f.Fuzz(func(t *testing.T, depth int, scheme string) {
		if depth < 0 || depth > 500 {
			return
		}
		if depth > maxExactJSONDepth+1 {
			nested := strings.Repeat("[", depth) + strings.Repeat("]", depth)
			if _, _, err := OpenAPI([]byte(nested)); err == nil {
				t.Fatalf("expected depth %d JSON to fail", depth)
			}
			return
		}
		// Valid OpenAPI with security: [{}] (explicit anonymous) and case-insensitive scheme
		doc := `{"openapi":"3.1.0","info":{"title":"T"},"servers":[{"url":"https://api.test"}],"components":{"securitySchemes":{"auth":{"type":"http","scheme":"` + scheme + `"}}},"paths":{"/pub":{"get":{"security":[{}],"responses":{"200":{"description":"ok"}}}},"\/priv":{"post":{"security":[{"auth":[]}],"requestBody":{"content":{"application/x-www-form-urlencoded; charset=utf-8":{"example":{"k":"v"}}}},"responses":{"200":{"description":"ok"}}}}}}`
		col, warnings, err := OpenAPI([]byte(doc))
		if err != nil {
			t.Skip()
		}
		if len(col.Items) != 2 {
			t.Fatalf("items = %d", len(col.Items))
		}
		for _, w := range warnings {
			if strings.Contains(w, "组合鉴权") {
				t.Fatalf("security:[{}] falsely warned: %v", warnings)
			}
		}
		if strings.EqualFold(scheme, "bearer") && col.Items[0].Request.Auth.Type != "bearer" {
			t.Fatalf("case-insensitive bearer failed: %+v", col.Items[0].Request.Auth)
		}
		if col.Items[0].Request.Body.Type != "urlencoded" {
			t.Fatalf("parameterized form mime failed: %+v", col.Items[0].Request.Body)
		}
	})
}

func FuzzHARParamsWithTextAndInsomniaDeepMerge(f *testing.F) {
	f.Add("fieldA", "valA")
	f.Add("user", "alice")
	f.Fuzz(func(t *testing.T, key, val string) {
		if key == "" || strings.ContainsAny(key+val, "\"\\\r\n") {
			return
		}
		harDoc := map[string]any{
			"log": map[string]any{
				"entries": []any{
					map[string]any{
						"request": map[string]any{
							"method":  "POST",
							"url":     "https://api.test/form",
							"headers": []any{map[string]string{"name": "Content-Type", "value": "multipart/form-data; boundary=old"}},
							"postData": map[string]any{
								"mimeType": "multipart/form-data; boundary=old",
								"text":     "--old\r\n...",
								"params":   []any{map[string]string{"name": key, "value": val}},
							},
						},
					},
				},
			},
		}
		raw, _ := json.Marshal(harDoc)
		col, _, err := HAR(raw)
		if err != nil || len(col.Items) != 1 {
			t.Fatalf("HAR failed: %v", err)
		}
		req := col.Items[0].Request
		if req.Body.Type != "formdata" || len(req.Body.FormData) != 1 || req.Body.FormData[0].Value != val {
			t.Fatalf("HAR params ignored when text present: %+v", req.Body)
		}
		for _, h := range req.Headers {
			if strings.EqualFold(h.Key, "Content-Type") && h.Enabled {
				t.Fatalf("stale multipart Content-Type was not disabled: %+v", h)
			}
		}
		// Insomnia deep-merge nested env objects
		insomniaDoc := map[string]any{
			"_type": "export",
			"resources": []any{
				map[string]any{"_id": "wrk_1", "_type": "workspace", "name": "W"},
				map[string]any{"_id": "env_base", "_type": "environment", "parentId": "wrk_1", "name": "Base", "data": map[string]any{"target": map[string]any{"url": "https://a.test", "token": "old"}}},
				map[string]any{"_id": "env_sub", "_type": "environment", "parentId": "env_base", "name": "Sub", "data": map[string]any{"target": map[string]any{"token": val}}},
			},
		}
		insRaw, _ := json.Marshal(insomniaDoc)
		_, envs, _, err := Insomnia(insRaw)
		if err != nil || len(envs) < 2 {
			t.Fatalf("Insomnia failed: %v", err)
		}
		sub := envs[1]
		var foundURL, foundToken bool
		for _, kv := range sub.Variables {
			if kv.Key == "target.url" && kv.Value == "https://a.test" {
				foundURL = true
			}
			if kv.Key == "target.token" && kv.Value == val {
				foundToken = true
			}
		}
		if !foundURL || !foundToken {
			t.Fatalf("Insomnia sub-environment lost inherited nested key: %+v", sub.Variables)
		}
	})
}
