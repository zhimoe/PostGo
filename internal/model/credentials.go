package model

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// IsSensitiveName identifies conventional credential fields.
func IsSensitiveName(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "auth", "authorization", "proxy-authorization", "www-authenticate", "cookie", "cookie2", "set-cookie", "x-amz-signature":
		return true
	}
	squashed := strings.NewReplacer("-", "", "_", "").Replace(name)
	for _, term := range []string{"apikey", "token", "secret", "password", "credential", "sessionid"} {
		if strings.Contains(squashed, term) {
			return true
		}
	}
	return false
}

// EffectiveAuth follows the collection and folder chain for an inherited request.
func EffectiveAuth(request Auth, collection *Collection, itemID string) Auth {
	if request.Type != "inherit" || collection == nil {
		return request
	}
	var effective Auth
	if collection.Auth != nil {
		effective = *collection.Auth
	}
	var walk func([]Item, Auth) (Auth, bool)
	walk = func(items []Item, inherited Auth) (Auth, bool) {
		for _, item := range items {
			local := inherited
			if item.Auth != nil && item.Auth.Type != "inherit" {
				local = *item.Auth
			}
			if item.ID == itemID {
				return local, true
			}
			if auth, found := walk(item.Items, local); found {
				return auth, true
			}
		}
		return Auth{}, false
	}
	if auth, found := walk(collection.Items, effective); found {
		return auth
	}
	return effective
}

// ItemAuthSnapshot indexes inherited credentials in tree order for a collection run.
func ItemAuthSnapshot(collection Collection) map[string]Auth {
	effective := make(map[string]Auth)
	var base Auth
	if collection.Auth != nil {
		base = *collection.Auth
	}
	var walk func([]Item, Auth)
	walk = func(items []Item, inherited Auth) {
		for _, item := range items {
			auth := inherited
			if item.Auth != nil && item.Auth.Type != "inherit" {
				auth = *item.Auth
			}
			if _, exists := effective[item.ID]; !exists {
				effective[item.ID] = auth
			}
			walk(item.Items, auth)
		}
	}
	walk(collection.Items, base)
	return effective
}

// RedactHistory removes structured credentials before history is persisted.
func RedactHistory(entry *HistoryEntry) {
	RedactHistoryAuth(entry, entry.Request.Auth)
}

// RedactHistoryAuth also recognizes a custom API key inherited from a parent.
func RedactHistoryAuth(entry *HistoryEntry, effective Auth) {
	previous := entry.Request
	entry.Request = CloneRequest(entry.Request)
	r := &entry.Request
	r.Auth.Password = redactLiteral(r.Auth.Password)
	r.Auth.Username = redactLiteral(r.Auth.Username)
	r.Auth.Token = redactLiteral(r.Auth.Token)
	r.Auth.Value = redactLiteral(r.Auth.Value)
	isSecret := func(key string) bool {
		return IsSensitiveName(key) || (effective.Type == "apikey" && effective.Key != "" && strings.EqualFold(key, effective.Key))
	}
	for i, row := range r.Headers {
		if isSecret(row.Key) {
			r.Headers[i].Value = redactLiteral(row.Value)
		}
	}
	for _, rows := range [][]KV{r.Params, r.Body.FormData, r.Body.URLEncoded} {
		for i, row := range rows {
			if isSecret(row.Key) && row.Kind != "file" && row.Kind != "file-text" {
				rows[i].Value = redactLiteral(row.Value)
			}
		}
	}
	r.URL = redactURL(r.URL, isSecret, true)
	var contentType string
	for _, header := range r.Headers {
		if header.Enabled && strings.EqualFold(header.Key, "Content-Type") {
			contentType = header.Value
			break
		}
	}
	if r.Body.Type == "raw" {
		r.Body.Raw = redactBody(r.Body.Raw, contentType, r.Body.Lang, isSecret, true)
	}
	if r.Body.Type == "curl-data" {
		for i, part := range r.Body.Data {
			if part.Mode == "" && part.Text != "" {
				if strings.Contains(part.Text, "=") && !strings.HasPrefix(strings.TrimSpace(part.Text), "{") && !strings.HasPrefix(strings.TrimSpace(part.Text), "[") && !strings.HasPrefix(strings.TrimSpace(part.Text), "<") {
					r.Body.Data[i].Text = redactForm(part.Text, isSecret, true)
				} else {
					r.Body.Data[i].Text = redactBody(part.Text, contentType, "", isSecret, true)
				}
			}
		}
	}
	if r.Body.Type == "graphql" {
		if containsTextCredential(r.Body.GraphQL.Query, isSecret) {
			r.Body.GraphQL.Query = ""
		}
		r.Body.GraphQL.Variables = redactBody(r.Body.GraphQL.Variables, "application/json", "json", isSecret, true)
	}
	responseRedacted := false
	if entry.Response != nil {
		prevResp := entry.Response
		entry.Response = CloneResponse(entry.Response)
		if len(entry.Response.Cookies) > 0 {
			responseRedacted = true
		}
		entry.Response.Cookies = nil
		entry.Response.Body = redactBody(entry.Response.Body, entry.Response.ContentType, "", isSecret, false)
		if entry.Response.Body != prevResp.Body {
			responseRedacted = true
		}
		headers := entry.Response.Headers[:0]
		for _, header := range entry.Response.Headers {
			if !isSecret(header.Name) {
				headers = append(headers, header)
			} else {
				responseRedacted = true
			}
		}
		entry.Response.Headers = headers
		ctLower := strings.ToLower(entry.Response.ContentType)
		if entry.Response.IsBinary && entry.Response.BodyBase64 != "" &&
			(strings.Contains(ctLower, "json") || strings.Contains(ctLower, "xml") || strings.Contains(ctLower, "form") || strings.Contains(ctLower, "text")) {
			entry.Response.BodyBase64 = ""
			entry.Response.Truncated = true
			responseRedacted = true
		}
		entry.Response.URL = redactURL(entry.Response.URL, isSecret, false)
		if entry.Response.URL != prevResp.URL {
			responseRedacted = true
		}
		for i, hop := range entry.Response.Redirects {
			entry.Response.Redirects[i] = redactURL(hop, isSecret, false)
			if entry.Response.Redirects[i] != prevResp.Redirects[i] {
				responseRedacted = true
			}
		}
	}
	entry.Redacted = entry.Redacted || responseRedacted || r.URL != previous.URL || r.Auth != previous.Auth ||
		!slices.Equal(r.Params, previous.Params) || !slices.Equal(r.Headers, previous.Headers) ||
		!slices.Equal(r.Body.FormData, previous.Body.FormData) || !slices.Equal(r.Body.URLEncoded, previous.Body.URLEncoded) ||
		!slices.Equal(r.Body.Data, previous.Body.Data) ||
		r.Body.Raw != previous.Body.Raw || r.Body.GraphQL.Query != previous.Body.GraphQL.Query ||
		r.Body.GraphQL.Variables != previous.Body.GraphQL.Variables
}

var standaloneTemplate = regexp.MustCompile(`^\{\{\s*[^{}\s]+\s*\}\}$`)

func redactLiteral(value string) string {
	template := value
	for _, prefix := range []string{"bearer ", "basic "} {
		if len(template) >= len(prefix) && strings.EqualFold(template[:len(prefix)], prefix) {
			template = template[len(prefix):]
			break
		}
	}
	if standaloneTemplate.MatchString(template) {
		return value
	}
	return ""
}

func redactURL(raw string, secret func(string) bool, keepTemplates bool) string {
	base, fragment, hasFragment := strings.Cut(raw, "#")
	base, query, hasQuery := strings.Cut(base, "?")
	if parsed, err := url.Parse(base); err == nil && parsed.User != nil {
		parsed.User = nil
		base = parsed.String()
	}
	if hasQuery {
		fields := redactForm(query, secret, keepTemplates)
		if fields != "" || query == "" {
			base += "?" + fields
		}
	}
	if hasFragment {
		base += "#" + redactForm(fragment, secret, keepTemplates)
	}
	return base
}

func redactForm(encoded string, secret func(string) bool, keepTemplates bool) string {
	var fields []string
	for field := range strings.SplitSeq(encoded, "&") {
		key, value, _ := strings.Cut(field, "=")
		decoded, _ := url.QueryUnescape(key)
		if secret(decoded) {
			decodedValue, _ := url.QueryUnescape(value)
			if !keepTemplates || redactLiteral(decodedValue) == "" {
				continue
			}
		}
		fields = append(fields, field)
	}
	return strings.Join(fields, "&")
}

var textCredentialField = regexp.MustCompile(`(?:^|[\s"';&,(\[{])([a-zA-Z0-9_.-]+)\s*["']?\s*[:=]`)

func redactBody(body, contentType, language string, secret func(string) bool, keepTemplates bool) string {
	text := strings.TrimSpace(body)
	media, _, _ := mime.ParseMediaType(contentType)
	switch {
	case text == "":
		return body
	case media == "application/x-www-form-urlencoded":
		return redactForm(body, secret, keepTemplates)
	case language == "json" || strings.HasSuffix(media, "/json") || strings.HasSuffix(media, "+json") ||
		strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
		if !jsontext.Value(text).IsValid() {
			return ""
		}
		return redactJSON(body, secret, keepTemplates)
	case language == "xml" || strings.HasSuffix(media, "/xml") || strings.HasSuffix(media, "+xml"):
		if xmlContainsCredential(body, secret, true) {
			return ""
		}
	default:
		if strings.HasPrefix(text, "<") && xmlContainsCredential(body, secret, false) {
			return ""
		}
		if containsTextCredential(body, secret) {
			return ""
		}
	}
	return body
}

func containsTextCredential(body string, secret func(string) bool) bool {
	for match := textCredentialField.FindStringSubmatchIndex(body); match != nil; match = textCredentialField.FindStringSubmatchIndex(body) {
		if secret(body[match[2]:match[3]]) {
			return true
		}
		body = body[match[1]:]
	}
	return false
}

func xmlContainsCredential(body string, secret func(string) bool, strict bool) bool {
	decoder := xml.NewDecoder(strings.NewReader(body))
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return false
			}
			return strict
		}
		if start, ok := token.(xml.StartElement); ok {
			if secret(start.Name.Local) {
				return true
			}
			for _, attr := range start.Attr {
				if secret(attr.Name.Local) {
					return true
				}
			}
		}
	}
}

func redactJSON(text string, secret func(string) bool, keepTemplates bool) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return text
	}
	value, changed := redactJSONValue(jsontext.Value(trimmed), secret, keepTemplates, 0)
	if changed {
		return string(value)
	}
	return text
}

func redactJSONValue(value jsontext.Value, secret func(string) bool, keepTemplates bool, depth int) (jsontext.Value, bool) {
	if depth > 128 {
		return jsontext.Value("null"), true
	}
	switch value.Kind() {
	case '{':
		var fields map[string]jsontext.Value
		if json.Unmarshal(value, &fields) != nil {
			return value, false
		}
		changed := false
		for name, field := range fields {
			if secret(name) {
				var text string
				if keepTemplates && json.Unmarshal(field, &text) == nil && redactLiteral(text) != "" {
					continue
				}
				delete(fields, name)
				changed = true
			} else if nested, ok := redactJSONValue(field, secret, keepTemplates, depth+1); ok {
				fields[name] = nested
				changed = true
			}
		}
		if changed {
			encoded, err := json.Marshal(fields, json.Deterministic(true))
			if err == nil {
				return encoded, true
			}
		}
	case '[':
		var fields []jsontext.Value
		if json.Unmarshal(value, &fields) != nil {
			return value, false
		}
		changed := false
		for i, field := range fields {
			if nested, ok := redactJSONValue(field, secret, keepTemplates, depth+1); ok {
				fields[i] = nested
				changed = true
			}
		}
		if changed {
			encoded, err := json.Marshal(fields)
			if err == nil {
				return encoded, true
			}
		}
	}
	return value, false
}
