package main

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"postgo/internal/model"
)

func TestEmbeddedFrontendCallsExposedBridgeMethods(t *testing.T) {
	literalCall := regexp.MustCompile(`\b(?:call|callWith)\(\s*"([A-Z][A-Za-z0-9]+)"`)
	typ := reflect.TypeFor[*API]()
	err := fs.WalkDir(assets, "web", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		raw, err := fs.ReadFile(assets, path)
		if err != nil {
			return err
		}
		for _, call := range literalCall.FindAllSubmatch(raw, -1) {
			if _, exists := typ.MethodByName(string(call[1])); !exists {
				t.Errorf("%s calls missing bridge method %s", path, call[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func FuzzHTTPFileRevisionRejectsStaleSave(f *testing.F) {
	f.Add("GET https://example.test/a", "GET https://example.test/b", "external edit")
	f.Add("", "new text", "overwrite attempt")
	f.Fuzz(func(t *testing.T, initial, external, attempted string) {
		if initial == external || len(initial)+len(external)+len(attempted) > 100000 {
			t.Skip()
		}
		path := filepath.Join(t.TempDir(), "file.http")
		if err := writeHTTPDocument(path, []byte(initial), ""); err != nil {
			t.Fatal(err)
		}
		if err := writeHTTPDocument(path, []byte(external), ""); err != nil {
			t.Fatal(err)
		}
		if err := writeHTTPDocument(path, []byte(attempted), fileRevision([]byte(initial))); err == nil {
			t.Fatal("stale write succeeded")
		}
		if actual, err := readTextFile(path); err != nil || string(actual) != external {
			t.Fatalf("stale write replaced the file: %q, %v", actual, err)
		}
	})
}

func FuzzRunAttachmentPathsStayStable(f *testing.F) {
	f.Add("docs")
	f.Add("数据")
	f.Fuzz(func(t *testing.T, name string) {
		if len(name) > 80 || strings.ContainsAny(name, "\x00{}\n\r/:\\") {
			t.Skip()
		}
		api := newTestAPI(t)
		options := model.SendOptions{FilePath: filepath.Join(t.TempDir(), "script.http")}
		options.RunID = api.BeginRun(options)
		defer api.EndRun(options.RunID)
		request := model.Request{Body: model.Body{Type: "binary", File: name + "{{$uuid}}.bin"}}
		first, err := api.AttachmentPaths(request, options)
		if err != nil || len(first) != 1 {
			t.Fatalf("first approval = %v, err = %v", first, err)
		}
		second, err := api.AttachmentPaths(request, options)
		if err != nil || !slices.Equal(first, second) || !strings.HasSuffix(request.Body.File, "{{$uuid}}.bin") {
			t.Fatalf("resolved attachment changed = %v, %v, %v", first, second, err)
		}
	})
}

func TestJSONPointerPreservesNumberAndUpdatesOnlySelectedVariable(t *testing.T) {
	api := newTestAPI(t)
	environment := api.EnvironmentData().Environments[0]
	const data = `{"a/b":[9007199254740993,{"~": "secret"}]}`
	if err := api.ExtractResponseVariable(data, "/a~1b/0", environment.ID, "large"); err != nil {
		t.Fatal(err)
	}
	variables := api.EnvironmentData().Environments[0].Variables
	if len(variables) != len(environment.Variables)+1 || !slices.Equal(variables[:len(environment.Variables)], environment.Variables) ||
		variables[len(variables)-1].Value != "9007199254740993" {
		t.Fatalf("unrelated variables or precision were changed: %+v", variables)
	}
	for _, bad := range []string{"/a~2b", "/a~1b/01", "/missing", "a~1b/1", "/a~1b/999"} {
		if err := api.ExtractResponseVariable(data, bad, environment.ID, "large"); err == nil {
			t.Fatalf("invalid pointer was accepted: %q", bad)
		}
	}
	got, err := jsonPointer(data, "/a~1b/1/~0")
	if err != nil || got != "secret" {
		t.Fatalf("pointer = %q, err = %v", got, err)
	}
	if !slices.Equal(variables, api.EnvironmentData().Environments[0].Variables) {
		t.Fatal("invalid pointer changed variables")
	}
}

func FuzzJSONPointerExtraction(f *testing.F) {
	f.Add("a/b", "val~1")
	f.Add("~key", "9007199254740993")
	f.Fuzz(func(t *testing.T, key, value string) {
		if key == "" || strings.ContainsAny(key+value, "\"\\\x00\r\n") {
			return
		}
		escaped := strings.NewReplacer("~", "~0", "/", "~1").Replace(key)
		body := `{"` + key + `":"` + value + `"}`
		got, err := jsonPointer(body, "/"+escaped)
		if err != nil || got != value {
			t.Fatalf("jsonPointer(%q, %q) = %q, %v (want %q)", body, "/"+escaped, got, err, value)
		}
	})
}
