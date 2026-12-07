package model

import (
	json "encoding/json/v2"
	"encoding/xml"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func FuzzGraphQLPreservesIntegerLexemes(f *testing.F) {
	f.Add(int64(9007199254740993))
	f.Add(int64(-9223372036854775807))
	f.Fuzz(func(t *testing.T, id int64) {
		number := strconv.FormatInt(id, 10)
		draft := GraphQLBody{Query: "query { item(id: {{id}}) { id } }", Variables: `{"id":{{id}}}`}
		raw, err := GraphQLPayload(draft, func(value string) string {
			return strings.ReplaceAll(value, "{{id}}", number)
		})
		if err != nil || !strings.Contains(string(raw), `"id":`+number+"}") ||
			!strings.Contains(string(raw), "item(id: "+number+")") {
			t.Fatalf("GraphQL integer changed: %s, %v", raw, err)
		}
	})
}

func FuzzRedactRecognizedCredentials(f *testing.F) {
	f.Add("first second", "keep-this")
	f.Add("中文&x", "visible")
	f.Fuzz(func(t *testing.T, token, visible string) {
		if len(token)+len(visible) > 10000 {
			t.Skip()
		}
		token = "secret-" + token
		form := "password=" + url.QueryEscape(token) + "&name=" + url.QueryEscape(visible)
		item := HistoryEntry{
			Request: Request{URL: "https://example.test/?" + form, Body: Body{Type: "raw", Raw: form},
				Headers: []KV{{Key: "Content-Type", Value: "application/x-www-form-urlencoded", Enabled: true}}},
		}
		RedactHistory(&item)
		parsed, err := url.Parse(item.Request.URL)
		body, bodyErr := url.ParseQuery(item.Request.Body.Raw)
		if err != nil || bodyErr != nil || parsed.Query().Has("password") || body.Has("password") ||
			body.Get("name") != visible || !item.Redacted {
			t.Fatalf("form/query redaction changed unrelated content or retained the password: %+v", item.Request)
		}
		raw, err := json.Marshal(map[string]any{"data": []any{map[string]string{"access_token": token, "label": visible}}})
		if err != nil {
			t.Skip()
		}
		item.Response = &Response{ContentType: "application/json", Body: string(raw)}
		RedactHistory(&item)
		var response struct {
			Data []map[string]string `json:"data"`
		}
		if err := json.Unmarshal([]byte(item.Response.Body), &response); err != nil || len(response.Data) != 1 ||
			len(response.Data[0]) != 1 || response.Data[0]["label"] != visible {
			t.Fatalf("nested credential redaction = %s (%v)", item.Response.Body, err)
		}
		var escaped strings.Builder
		if err := xml.EscapeText(&escaped, []byte(token)); err != nil {
			t.Fatal(err)
		}
		item.Response = &Response{ContentType: "text/xml", Body: "<record><password>" + escaped.String() + "</password></record>"}
		RedactHistory(&item)
		if item.Response.Body != "" {
			t.Fatal("XML password retained")
		}
	})
}

func TestRedactionDropsTruncatedJSONAndLookalikeTemplates(t *testing.T) {
	item := HistoryEntry{Request: Request{Auth: Auth{Type: "bearer", Token: "{{var}}extra}}"}},
		Response: &Response{ContentType: "application/json", Body: `{"password":"retained-before-truncation","result":`, Truncated: true}}
	RedactHistory(&item)
	if item.Request.Auth.Token != "" || item.Response.Body != "" {
		t.Fatalf("credentials remain: %+v", item)
	}
}

func FuzzInheritedAuthSnapshot(f *testing.F) {
	f.Add([]byte{0, 1, 1, 2})
	f.Add([]byte{2, 0, 0})
	f.Fuzz(func(t *testing.T, auth []byte) {
		if len(auth) > 200 {
			t.Skip()
		}
		const token = "fixture"
		collection := Collection{Auth: &Auth{Type: "bearer", Token: token}}
		items := &collection.Items
		for i, flag := range auth {
			id := string(rune(i + 'a'))
			item := Item{Kind: "folder", ID: id}
			switch flag % 3 {
			case 0:
				item.Auth = &Auth{Type: "none"}
			case 1:
				item.Auth = &Auth{Type: "apikey", Value: id}
			}
			*items = append(*items, item)
			items = &(*items)[len(*items)-1].Items
		}
		snapshot := ItemAuthSnapshot(collection)
		if len(snapshot) != len(auth) {
			t.Fatalf("snapshot length = %d, expected %d", len(snapshot), len(auth))
		}
		for id, inherited := range snapshot {
			if expected := EffectiveAuth(Auth{Type: "inherit"}, &collection, id); inherited != expected {
				t.Fatalf("%q: frozen = %+v, effective = %+v", id, inherited, expected)
			}
		}
	})
}

func FuzzRedactAllBodyAndResponseShapes(f *testing.F) {
	f.Add("secret-val-123")
	f.Add("tok_999")
	f.Fuzz(func(t *testing.T, secret string) {
		if len(secret) < 4 || strings.ContainsAny(secret, "{}\r\n&<>\"' ") {
			return
		}
		// 1. curl-data text part
		e1 := HistoryEntry{
			Request: Request{
				Body: Body{Type: "curl-data", Data: []DataPart{{Text: "password=" + secret + "&ok=1"}}},
			},
		}
		RedactHistory(&e1)
		if strings.Contains(e1.Request.Body.Data[0].Text, secret) || !e1.Redacted {
			t.Fatalf("curl-data leaked secret or Redacted=false: %+v", e1)
		}
		// 2. GraphQL query inline credential
		e2 := HistoryEntry{
			Request: Request{
				Body: Body{Type: "graphql", GraphQL: GraphQLBody{Query: `mutation { login(password: "` + secret + `") }`}},
			},
		}
		RedactHistory(&e2)
		if strings.Contains(e2.Request.Body.GraphQL.Query, secret) || !e2.Redacted {
			t.Fatalf("GraphQL.Query leaked secret: %+v", e2)
		}
		// 3. Unlabelled XML & comma-delimited text in response -> sets entry.Redacted
		e3 := HistoryEntry{
			Response: &Response{ContentType: "text/plain", Body: "<auth><password>" + secret + "</password></auth>"},
		}
		RedactHistory(&e3)
		if strings.Contains(e3.Response.Body, secret) || !e3.Redacted {
			t.Fatalf("unlabelled XML response leaked secret or Redacted=false: %+v", e3)
		}
		e4 := HistoryEntry{
			Response: &Response{ContentType: "text/plain", Body: "user=alice,password=" + secret},
		}
		RedactHistory(&e4)
		if strings.Contains(e4.Response.Body, secret) || !e4.Redacted {
			t.Fatalf("comma-delimited response leaked secret: %+v", e4)
		}
		// 4. Case-insensitive bearer template preserved
		e5 := HistoryEntry{
			Request: Request{Headers: []KV{{Key: "Authorization", Value: "bearer {{tok}}", Enabled: true}}},
		}
		RedactHistory(&e5)
		if e5.Request.Headers[0].Value != "bearer {{tok}}" {
			t.Fatalf("lowercase bearer template was stripped: %q", e5.Request.Headers[0].Value)
		}
	})
}
