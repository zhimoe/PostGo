package query

import (
	"net/url"
	"strings"
	"testing"

	"postgo/internal/model"
)

func FuzzRepeatedQueryValuesPreserveBoundaries(f *testing.F) {
	f.Add("A&B", "2/3", "%")
	f.Add("中文", "", "+")
	f.Fuzz(func(t *testing.T, a, b, resolved string) {
		if len(a)+len(b)+len(resolved) > 10000 {
			t.Skip()
		}
		input := "https://example.test/?q=" + url.QueryEscape(a) + "&q=" + url.QueryEscape(b) +
			"&marker=%2f&templ={{value}}&disabled=raw#anchor"
		rows := Parse(input)
		rows[len(rows)-1].Enabled = false
		resolve := func(value string) string {
			if value == "{{value}}" {
				return resolved
			}
			return value
		}
		got := Build(input, rows, resolve)
		template := url.QueryEscape(resolved)
		if resolved == "{{value}}" {
			template = resolved
		}
		want := "https://example.test/?q=" + url.QueryEscape(resolve(a)) + "&q=" + url.QueryEscape(resolve(b)) +
			"&marker=%2f&templ=" + template + "#anchor"
		if got != want {
			t.Fatalf("query boundaries changed: got %q, want %q", got, want)
		}
	})
}

func TestBuildPreservesRepeatedValuesAndVariableBoundaries(t *testing.T) {
	template := "{{host}}/items?company={{name}}&flag&mark=%2f#section"
	rows := Parse(template)
	rows = append(rows,
		model.KV{Key: "tag", Value: "one", Enabled: true},
		model.KV{Key: "tag", Value: "two", Enabled: true},
	)
	resolve := strings.NewReplacer("{{host}}", "https://example.test", "{{name}}", "A&B").Replace
	want := "https://example.test/items?company=A%26B&flag&mark=%2f&tag=one&tag=two#section"
	if got := Build(template, rows, resolve); got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestBuildDisabledQueryRows(t *testing.T) {
	rows := []model.KV{
		{Key: "same", Value: "off"},
		{Key: "same", Value: "on", Enabled: true},
		{Key: "off", Value: "3"},
	}
	const want = "https://example.test/?same=on&middle=%2f"
	if got := Build("https://example.test/?same=on&middle=%2f&off=3", rows, nil); got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func FuzzBuildWithResolvedBaseQueryAndFragment(f *testing.F) {
	f.Add("https://api.test/v1?x=1", "y", "2")
	f.Add("https://api.test/v1#sec", "y", "2")
	f.Add("https://api.test/v1?x=1#sec", "y", "a&b")
	f.Fuzz(func(t *testing.T, resolvedBase, key, val string) {
		if key == "" || !strings.HasPrefix(resolvedBase, "https://") {
			return
		}
		got := Build("{{endpoint}}", []model.KV{{Key: key, Value: val, Enabled: true}}, func(s string) string {
			if s == "{{endpoint}}" {
				return resolvedBase
			}
			return s
		})
		beforeFrag, _, _ := strings.Cut(got, "#")
		if strings.Count(beforeFrag, "?") > 1 {
			t.Fatalf("Build produced multiple '?' in %q (base=%q)", got, resolvedBase)
		}
		if strings.Contains(got, "#") {
			_, frag, _ := strings.Cut(got, "#")
			if strings.Contains(frag, "?"+key+"=") {
				t.Fatalf("Build placed query after fragment in %q", got)
			}
		}
	})
}
