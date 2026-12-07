package httpfile

import (
	"path/filepath"
	"strings"
	"testing"

	"postgo/internal/model"
)

func FuzzMultipartExportBoundaryAndAttachment(f *testing.F) {
	f.Add("notes", "a\n--PostGoBoundary\nb")
	f.Add("文件", "item value")
	f.Fuzz(func(t *testing.T, base, body string) {
		if len(base)+len(body) > 1000 || strings.ContainsAny(base, "\x00\n\r\t/:\\\"") ||
			strings.ContainsAny(body, "\x00\r") || strings.Contains(body, "###") ||
			strings.Contains(body, "{%") || strings.Contains(body, ".js") {
			t.Skip()
		}
		lines := "first\n" + body + "\nlast"
		path := filepath.Join(t.TempDir(), "f-"+base+".txt")
		r := model.Request{Method: "POST", URL: "https://example.test/", Body: model.Body{Type: "formdata",
			FormData: []model.KV{{Key: "note", Value: lines, Enabled: true},
				{Key: "file", Value: path, Kind: "file", Enabled: true}}}}
		exported := Generate(model.Collection{Items: []model.Item{{Name: "multipart", Request: &r}}})
		parsed := Parse(exported, "")
		if len(parsed.Errors) != 0 || len(parsed.Requests) != 1 {
			t.Fatalf("multipart round trip failed: %v", parsed.Errors)
		}
		fields := parsed.Requests[0].Request.Body.FormData
		if len(fields) != 2 || fields[0].Value != lines || fields[1].Kind != "file" || fields[1].Value != path {
			t.Fatalf("field or attachment reference changed: %+v", fields)
		}
	})
}

func FuzzExportedRequestAliases(f *testing.F) {
	f.Add("中文", "测试", "request_2")
	f.Add("Example", "example_2", "EXAMPLE")
	f.Add("line one\nline two", "foo-bar", "_")
	f.Fuzz(func(t *testing.T, first, second, third string) {
		if len(first)+len(second)+len(third) > 10000 {
			t.Skip()
		}
		collection := model.Collection{Items: []model.Item{
			{Name: first, Request: &model.Request{URL: "https://example.test/one"}},
			{Kind: "folder", Name: second, Items: []model.Item{
				{Name: second, Request: &model.Request{URL: "https://example.test/two"}},
				{Name: third, Request: &model.Request{URL: "https://example.test/three"}},
			}},
			{Name: first, Request: &model.Request{URL: "https://example.test/four"}},
		}}
		output := Generate(collection)
		names := map[string]bool{}
		for line := range strings.SplitSeq(output, "\n") {
			if name, ok := strings.CutPrefix(line, "# @name "); ok {
				name = strings.ToLower(name)
				if name == "" || names[name] {
					t.Fatalf("duplicate/empty alias %q: %s", name, output)
				}
				names[name] = true
			}
		}
		parsed := Parse(output, "")
		if len(names) != 4 || len(parsed.Requests) != 4 || len(parsed.Errors) != 0 {
			t.Fatalf("export changed request count: %+v", parsed)
		}
	})
}

func FuzzHTTPFileBodyVarsIsolationAndFormDataRoundTrip(f *testing.F) {
	f.Add("hello", "value")
	f.Add("中文路径", "普通文本")
	f.Fuzz(func(t *testing.T, fieldName, fieldVal string) {
		if fieldName == "" || strings.ContainsAny(fieldName, "\r\n\"=;") || strings.ContainsAny(fieldVal, "\r\n") ||
			strings.HasPrefix(strings.TrimSpace(fieldVal), "< ") {
			return
		}
		// 1. @var = val inside a request body must not pollute FileVars
		doc := "@top = ok\n\n### Req\nPOST https://example.test/body HTTP/1.1\nContent-Type: text/plain\n\n@leaked = bad\n" + fieldVal + "\n"
		parsed := Parse(doc, "")
		if len(parsed.Requests) != 1 || parsed.FileVars["top"] != "ok" {
			t.Fatalf("parsed = %+v", parsed)
		}
		if _, leaked := parsed.FileVars["leaked"]; leaked {
			t.Fatalf("body line polluted FileVars: %+v", parsed.FileVars)
		}
		if strings.Contains(parsed.Requests[0].URL, "HTTP/1.1") {
			t.Fatalf("HTTP version was not stripped from URL: %q", parsed.Requests[0].URL)
		}
		// 2. Text-only formdata round-trips as formdata
		col := model.Collection{
			Name: "Col\nInjected",
			Items: []model.Item{
				{
					Name: "Form",
					Request: &model.Request{
						Method: "POST",
						URL:    "https://example.test/form",
						Body: model.Body{
							Type:     "formdata",
							FormData: []model.KV{{Key: fieldName, Value: fieldVal, Kind: "text", Enabled: true}},
						},
					},
				},
				{
					Name: "GQL",
					Request: &model.Request{
						Method: "POST",
						URL:    "https://example.test/gql",
						Body:   model.Body{Type: "graphql", GraphQL: model.GraphQLBody{Query: "{ ok }"}},
					},
				},
			},
		}
		out := Generate(col)
		reparsed := Parse(out, "")
		if len(reparsed.Requests) != 2 || len(reparsed.Errors) != 0 {
			t.Fatalf("roundtrip errors=%v requests=%d out=\n%s", reparsed.Errors, len(reparsed.Requests), out)
		}
		if reparsed.Requests[0].Request.Body.Type != "formdata" || len(reparsed.Requests[0].Request.Body.FormData) != 1 ||
			reparsed.Requests[0].Request.Body.FormData[0].Value != fieldVal {
			t.Fatalf("text-only formdata lost on round-trip: %+v", reparsed.Requests[0].Request.Body)
		}
		if ct := headerValue(reparsed.Requests[1].Request.Headers, "Content-Type"); ct != "application/json" {
			t.Fatalf("GraphQL export missing Content-Type: %q", ct)
		}
	})
}
