package vars

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"postgo/internal/model"
)

func FuzzResolveReportsCyclesAndBudget(f *testing.F) {
	f.Add(uint8(1), true)
	f.Add(uint8(4), false)
	f.Add(uint8(11), false)
	f.Fuzz(func(t *testing.T, count uint8, cycle bool) {
		size := 1 + int(count%20)
		env := make(map[string]string, size)
		for i := range size {
			env[fmt.Sprintf("v%d", i)] = fmt.Sprintf("{{v%d}}", i+1)
		}
		end := "literal"
		if cycle {
			end = "{{v0}}"
		}
		env[fmt.Sprintf("v%d", size-1)] = end
		got, missing := Resolve("{{v0}}", Scope{Env: env})
		if cycle || size > 6 {
			if len(missing) != 1 || got != "{{"+missing[0]+"}}" {
				t.Fatalf("residual placeholder = %q, missing = %v", got, missing)
			}
		} else if got != "literal" || len(missing) != 0 {
			t.Fatalf("fully resolved value = %q, missing = %v", got, missing)
		}
	})
}

func TestResolvePrecedence(t *testing.T) {
	scope := Scope{
		File:       map[string]string{"who": "file"},
		Env:        map[string]string{"who": "env", "host": "https://api.example.com", "nested": "{{host}}/v1"},
		Collection: map[string]string{"who": "collection", "token": "abc"},
		Globals:    map[string]string{"who": "global", "extra": "g"},
	}
	got, missing := Resolve("{{who}} {{host}} {{nested}} {{token}} {{extra}}", scope)
	want := "file https://api.example.com https://api.example.com/v1 abc g"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if len(missing) != 0 {
		t.Fatalf("missing: %v", missing)
	}
}

func TestResolveMissing(t *testing.T) {
	got, missing := Resolve("a={{a}} b={{b}} c={{c}}", Scope{Env: map[string]string{"a": "1"}})
	if got != "a=1 b={{b}} c={{c}}" {
		t.Fatalf("got %q", got)
	}
	if strings.Join(missing, ",") != "b,c" {
		t.Fatalf("missing: %v", missing)
	}
}

func TestResolveDynamic(t *testing.T) {
	out, _ := Resolve("{{$uuid}}|{{$timestamp}}|{{$randomInt}}|{{$isoTimestamp}}", Scope{})
	parts := strings.Split(out, "|")
	if len(parts) != 4 {
		t.Fatalf("parts: %v", parts)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(parts[0]) {
		t.Fatalf("uuid: %q", parts[0])
	}
	if parts[1] == "" || parts[2] == "" || !strings.Contains(parts[3], "T") {
		t.Fatalf("dynamic: %v", parts)
	}
}

func TestFromKVsSkipsDisabled(t *testing.T) {
	m := FromKVs([]model.KV{
		{Key: "a", Value: "1", Enabled: true},
		{Key: "b", Value: "2", Enabled: false},
	})
	if _, ok := m["b"]; ok {
		t.Fatal("disabled variable was used")
	}
	if m["a"] != "1" {
		t.Fatalf("m: %v", m)
	}
}

func TestResolveKVsKeepsFiles(t *testing.T) {
	rows := ResolveKVs([]model.KV{
		{Key: "X-{{k}}", Value: "{{v}}", Enabled: true},
		{Key: "X-File", Value: "{{v}}", Enabled: true, Kind: "file"},
	}, Scope{Env: map[string]string{"k": "A", "v": "42"}})
	if rows[0].Key != "X-A" || rows[0].Value != "42" {
		t.Fatalf("row: %+v", rows[0])
	}
	if rows[1].Value != "{{v}}" {
		t.Fatalf("file row resolved: %+v", rows[1])
	}
}
