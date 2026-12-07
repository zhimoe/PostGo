// Package vars resolves {{variables}} in requests.
package vars

import (
	"crypto/rand"
	"fmt"
	"math/big"
	mrand "math/rand/v2"
	"regexp"
	"strings"
	"time"
	"uuid"

	"postgo/internal/model"
)

// Scope holds the variable values visible to a request. File variables win,
// then the active environment, the collection, and finally globals.
type Scope struct {
	File       map[string]string
	Env        map[string]string
	Collection map[string]string
	Globals    map[string]string
}

// FromKVs turns enabled key/value rows into a map.
func FromKVs(kvs []model.KV) map[string]string {
	m := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		if kv.Enabled && kv.Key != "" {
			m[kv.Key] = kv.Value
		}
	}
	return m
}

// Lookup returns a variable's raw value.
func (s Scope) Lookup(name string) (string, bool) {
	if v, ok := s.File[name]; ok {
		return v, true
	}
	if v, ok := s.Env[name]; ok {
		return v, true
	}
	if v, ok := s.Collection[name]; ok {
		return v, true
	}
	if v, ok := s.Globals[name]; ok {
		return v, true
	}
	return "", false
}

var pattern = regexp.MustCompile(`\{\{\s*([^{}\s]+)\s*\}\}`)

// Resolve expands {{name}} recursively and reports placeholders left unresolved.
func Resolve(input string, scope Scope) (string, []string) {
	missing := []string{}
	seen := map[string]bool{}
	out := input
	for range 6 {
		changed := false
		out = pattern.ReplaceAllStringFunc(out, func(match string) string {
			name := pattern.FindStringSubmatch(match)[1]
			if strings.HasPrefix(name, "$") {
				if value, ok := dynamic(name); ok {
					changed = true
					return value
				}
			}
			if value, ok := scope.Lookup(name); ok {
				changed = true
				return value
			}
			if !seen[name] {
				seen[name] = true
				missing = append(missing, name)
			}
			return match
		})
		if !changed {
			break
		}
	}
	// The final substitution can leave a cycle or a chain that exceeds the budget.
	for _, match := range pattern.FindAllStringSubmatch(out, -1) {
		name := match[1]
		if !seen[name] {
			seen[name] = true
			missing = append(missing, name)
		}
	}
	return out, missing
}

// ResolveKVs resolves visible values, keeping the rows intact.
func ResolveKVs(kvs []model.KV, scope Scope) []model.KV {
	out := make([]model.KV, len(kvs))
	for i, kv := range kvs {
		if kv.Enabled && kv.Kind != "file" {
			kv.Value, _ = Resolve(kv.Value, scope)
		}
		kv.Key, _ = Resolve(kv.Key, scope)
		out[i] = kv
	}
	return out
}

func pick(values []string) string {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(values))))
	if err != nil {
		return values[mrand.IntN(len(values))]
	}
	return values[n.Int64()]
}

var (
	firstNames = []string{"Ada", "Alan", "Grace", "Linus", "Ken", "Barbara", "Edsger", "Margaret", "Dennis", "Radia"}
	lastNames  = []string{"Lovelace", "Turing", "Hopper", "Torvalds", "Thompson", "Liskov", "Dijkstra", "Hamilton", "Ritchie", "Perlman"}
	cities     = []string{"Shanghai", "Tokyo", "Berlin", "Paris", "London", "New York", "Toronto", "Sydney", "Seoul", "Singapore"}
	countries  = []string{"China", "Japan", "Germany", "France", "United Kingdom", "United States", "Canada", "Australia", "South Korea", "Singapore"}
	words      = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet"}
)

// dynamic returns Postman and IDEA built-in variables.
func dynamic(name string) (string, bool) {
	now := time.Now()
	switch name {
	case "$guid", "$uuid", "$randomUUID":
		return uuid.NewV4().String(), true
	case "$timestamp":
		return fmt.Sprintf("%d", now.Unix()), true
	case "$isoTimestamp":
		return now.UTC().Format(time.RFC3339), true
	case "$randomInt":
		return fmt.Sprintf("%d", mrand.IntN(1001)), true
	case "$randomFloat":
		return fmt.Sprintf("%.6f", mrand.Float64()*1000), true
	case "$randomBoolean":
		if mrand.IntN(2) == 0 {
			return "false", true
		}
		return "true", true
	case "$randomFirstName":
		return pick(firstNames), true
	case "$randomLastName":
		return pick(lastNames), true
	case "$randomUserName":
		return strings.ToLower(pick(firstNames)) + "_" + strings.ToLower(pick(lastNames)), true
	case "$randomEmail":
		return strings.ToLower(pick(firstNames)) + "." + strings.ToLower(pick(lastNames)) + "@example.com", true
	case "$randomPassword":
		return uuid.NewV4().String()[:16], true
	case "$randomCity":
		return pick(cities), true
	case "$randomCountry":
		return pick(countries), true
	case "$randomPhoneNumber":
		return fmt.Sprintf("1%010d", mrand.Int64N(10_000_000_000)), true
	case "$randomUrl":
		return "https://example.com/" + pick(words), true
	case "$randomIP":
		return fmt.Sprintf("%d.%d.%d.%d", mrand.IntN(256), mrand.IntN(256), mrand.IntN(256), mrand.IntN(256)), true
	case "$randomColor":
		return pick([]string{"red", "green", "blue", "yellow", "purple", "orange", "cyan"}), true
	case "$randomHexColor":
		return fmt.Sprintf("#%06x", mrand.IntN(1<<24)), true
	case "$randomAlphaNumeric":
		return uuid.NewV4().String()[:8], true
	case "$randomLoremWord":
		return pick(words), true
	case "$randomAbbreviation":
		return strings.ToUpper(pick(words))[:3], true
	case "$randomJobTitle":
		return pick([]string{"Software Engineer", "Product Manager", "Designer", "Data Scientist"}), true
	case "$randomCompanyName":
		return pick([]string{"Acme", "Globex", "Initech", "Umbrella", "Hooli"}), true
	}
	return "", false
}
