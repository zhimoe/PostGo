// Package query preserves URL query order, repeated parameters and templates.
package query

import (
	"net/url"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
)

type pair struct {
	key, value, raw string
}

func split(rawURL string) (base, raw, fragment string, hasQuery bool) {
	base, fragment, hasFragment := strings.Cut(rawURL, "#")
	if hasFragment {
		fragment = "#" + fragment
	}
	base, raw, hasQuery = strings.Cut(base, "?")
	return
}

func pairs(raw string) []pair {
	var result []pair
	for field := range strings.SplitSeq(raw, "&") {
		if field == "" {
			continue
		}
		key, value, _ := strings.Cut(field, "=")
		result = append(result, pair{decode(key), decode(value), field})
	}
	return result
}

// Parse returns editable query rows from an absolute URL or URL template.
func Parse(rawURL string) []model.KV {
	_, raw, _, _ := split(rawURL)
	result := []model.KV{}
	for _, p := range pairs(raw) {
		result = append(result, model.KV{ID: idgen.New("p_"), Key: p.key, Value: p.value, Enabled: true})
	}
	return result
}

// Build overlays table rows by key and resolves query values before escaping
// them. Fields whose values did not change retain their original encoding.
func Build(rawURL string, rows []model.KV, resolve func(string) string) string {
	base, raw, fragment, hasQuery := split(rawURL)
	fields := pairs(raw)
	table := make(map[string][]model.KV, len(rows))
	for _, row := range rows {
		group := table[row.Key]
		if row.Enabled && row.Key != "" {
			group = append(group, row)
		}
		table[row.Key] = group
	}
	next := make(map[string]int, len(table))
	var out []string
	for _, p := range fields {
		group, exists := table[p.key]
		if !exists {
			out = append(out, render(p.key, p.value, p, resolve))
			continue
		}
		i := next[p.key]
		if i < len(group) {
			row := group[i]
			out = append(out, render(row.Key, row.Value, p, resolve))
			next[p.key]++
		}
	}
	seen := make(map[string]int, len(table))
	for _, row := range rows {
		if !row.Enabled || row.Key == "" {
			continue
		}
		i := seen[row.Key]
		seen[row.Key]++
		if i >= next[row.Key] {
			out = append(out, render(row.Key, row.Value, pair{}, resolve))
		}
	}
	if resolve != nil {
		base, fragment = resolve(base), resolve(fragment)
		var baseQuery, baseFrag string
		var baseHasQuery bool
		base, baseQuery, baseFrag, baseHasQuery = split(base)
		if baseFrag != "" && fragment == "" {
			fragment = baseFrag
		}
		if baseHasQuery {
			hasQuery = true
			if baseQuery != "" {
				out = append([]string{baseQuery}, out...)
			}
		}
	}
	if len(out) == 0 && !(hasQuery && raw == "") {
		return base + fragment
	}
	return base + "?" + strings.Join(out, "&") + fragment
}

// Set replaces every occurrence of the supplied key with one value.
func Set(rawURL, key, value string, preserveTemplates bool) string {
	base, raw, fragment, _ := split(rawURL)
	var out []string
	added := false
	for _, p := range pairs(raw) {
		if p.key != key {
			out = append(out, p.raw)
			continue
		}
		if !added {
			out = append(out, encode(key, preserveTemplates)+"="+encode(value, preserveTemplates))
			added = true
		}
	}
	if !added {
		out = append(out, encode(key, preserveTemplates)+"="+encode(value, preserveTemplates))
	}
	return base + "?" + strings.Join(out, "&") + fragment
}

// AppendRaw adds an already encoded query string ahead of the fragment.
func AppendRaw(rawURL, suffix string) string {
	if suffix == "" {
		return rawURL
	}
	base, raw, fragment, _ := split(rawURL)
	if raw != "" {
		raw += "&"
	}
	return base + "?" + raw + suffix + fragment
}

func decode(raw string) string {
	decoded, err := url.QueryUnescape(raw)
	if err != nil {
		return raw
	}
	return decoded
}

func render(key, value string, old pair, resolve func(string) string) string {
	if resolve != nil {
		key, value = resolve(key), resolve(value)
	}
	if old.raw != "" && key == old.key && value == old.value {
		return old.raw
	}
	return encode(key, resolve == nil) + "=" + encode(value, resolve == nil)
}

func encode(value string, preserveTemplates bool) string {
	if !preserveTemplates {
		return url.QueryEscape(value)
	}
	var result strings.Builder
	for {
		before, rest, ok := strings.Cut(value, "{{")
		if !ok {
			result.WriteString(url.QueryEscape(value))
			return result.String()
		}
		name, after, ok := strings.Cut(rest, "}}")
		if !ok {
			result.WriteString(url.QueryEscape(value))
			return result.String()
		}
		result.WriteString(url.QueryEscape(before))
		result.WriteString("{{" + name + "}}")
		value = after
	}
}

// Remove drops a query key without normalizing other query fields.
func Remove(raw, key string) string {
	var out []string
	for _, p := range pairs(raw) {
		if p.key != key {
			out = append(out, p.raw)
		}
	}
	return strings.Join(out, "&")
}
