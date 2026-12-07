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
