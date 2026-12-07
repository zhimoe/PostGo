package curl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"postgo/internal/model"
	"postgo/internal/vars"
)

func TestParseBasic(t *testing.T) {
	req, warnings, err := Parse(`curl 'https://api.example.com/users?page=2&q=hello%20world' -H 'Accept: application/json' -H "Authorization: Bearer abc.def" -H 'X-Empty:'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if req.Method != "GET" || req.URL != "https://api.example.com/users?page=2&q=hello%20world" {
		t.Fatalf("got %s %s", req.Method, req.URL)
	}
	if len(req.Params) != 2 || req.Params[0].Key != "page" || req.Params[1].Value != "hello world" {
		t.Fatalf("params: %+v", req.Params)
	}
	if req.Auth.Type != "bearer" || req.Auth.Token != "abc.def" {
		t.Fatalf("auth: %+v", req.Auth)
	}
	if len(req.Headers) != 2 || req.Headers[0].Key != "Accept" || req.Headers[1].Key != "X-Empty" {
		t.Fatalf("headers: %+v", req.Headers)
	}
}

func TestParsePostJSON(t *testing.T) {
	req, _, err := Parse("curl -X POST https://httpbin.org/post \\\n  -H 'Content-Type: application/json' \\\n  --data-raw '{\"name\":\"PostGo\",\"ok\":true}'")
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" {
		t.Fatalf("method %s", req.Method)
	}
	if req.Body.Type != "raw" || req.Body.Lang != "json" || !strings.Contains(req.Body.Raw, "PostGo") {
		t.Fatalf("body: %+v", req.Body)
	}
}

func TestParseDerivedMethodName(t *testing.T) {
	req, _, err := Parse(`curl https://example.com/submit -d 'a=1'`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || !strings.HasPrefix(req.Name, "POST ") {
		t.Fatalf("request: %+v", req)
	}
}

func TestParseURLEncoded(t *testing.T) {
	req, _, err := Parse(`curl https://example.com -d 'a=1&b=hello world' -H 'Content-Type: application/x-www-form-urlencoded'`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" {
		t.Fatalf("method %s", req.Method)
	}
	if req.Body.Type != "urlencoded" || len(req.Body.URLEncoded) != 2 || req.Body.URLEncoded[1].Value != "hello world" {
		t.Fatalf("body: %+v", req.Body)
	}
}

func TestParseFormAndBasic(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	req, _, err := Parse("curl -F 'name=value' -F 'file=@" + file + ";type=text/plain' -u user:pass https://example.com/upload")
	if err != nil {
		t.Fatal(err)
	}
	if req.Auth.Type != "basic" || req.Auth.Username != "user" || req.Auth.Password != "pass" {
		t.Fatalf("auth: %+v", req.Auth)
	}
	if req.Body.Type != "formdata" || len(req.Body.FormData) != 2 {
		t.Fatalf("body: %+v", req.Body)
	}
	if req.Body.FormData[1].Kind != "file" || req.Body.FormData[1].Value != file {
		t.Fatalf("file: %+v", req.Body.FormData[1])
	}
}

func TestParseWindowsAndFlags(t *testing.T) {
	req, _, err := Parse("curl.exe \"https://example.com\" ^\n  -H \"Accept: text/plain\" ^\n  -L -k --max-time 2.5")
	if err != nil {
		t.Fatal(err)
	}
	if req.Settings.FollowRedirects == nil || !*req.Settings.FollowRedirects {
		t.Fatal("expected follow redirects")
	}
	if req.Settings.VerifyTLS == nil || *req.Settings.VerifyTLS {
		t.Fatal("expected insecure TLS")
	}
	if req.Settings.TimeoutMs != 2500 {
		t.Fatalf("timeout %d", req.Settings.TimeoutMs)
	}
	if len(req.Headers) != 1 || req.Headers[0].Key != "Accept" {
		t.Fatalf("headers %+v", req.Headers)
	}
}

func TestParseGetData(t *testing.T) {
	req, _, err := Parse(`curl --get --data-urlencode 'q=hello world' --data-urlencode 'n=2' 'https://example.com/search?x=1'`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Body.Type != "none" {
		t.Fatalf("req: %+v", req)
	}
	if !strings.Contains(req.URL, "q=hello+world") || !strings.Contains(req.URL, "n=2") || !strings.Contains(req.URL, "x=1") {
		t.Fatalf("url: %s", req.URL)
	}
	if len(req.Params) != 3 {
		t.Fatalf("params: %+v", req.Params)
	}
}

func TestParseCookiesAndHead(t *testing.T) {
	req, _, err := Parse(`curl -I -b 'a=1; b=2' https://example.com`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "HEAD" {
		t.Fatalf("method %s", req.Method)
	}
	if got := headerValue(req.Headers, "Cookie"); got != "a=1; b=2" {
		t.Fatalf("cookie %q", got)
	}
}

func TestParseUploadAndUnknown(t *testing.T) {
	req, warnings, err := Parse(`curl -T /tmp/upload.bin --weird-flag https://example.com/put`)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "PUT" || req.Body.Type != "binary" || req.Body.File != "/tmp/upload.bin" {
		t.Fatalf("req: %+v", req)
	}
	if len(warnings) == 0 {
		t.Fatal("expected a warning for the unknown flag")
	}
}

func TestParseErrors(t *testing.T) {
	if _, _, err := Parse("wget https://example.com"); err == nil {
		t.Fatal("expected error for non-curl command")
	}
	if _, _, err := Parse("echo 'hello'"); err == nil {
		t.Fatal("expected error for non-curl command")
	}
	if _, _, err := Parse(`curl -X POST`); err == nil {
		t.Fatal("expected error for missing URL")
	}
	if _, _, err := Parse(`curl "https://example.com`); err == nil {
		t.Fatal("expected error for unclosed quote")
	}
}

func TestGenerateRoundTrip(t *testing.T) {
	req := model.Request{
		Name:   "创建用户",
		Method: "POST",
		URL:    "https://api.example.com/users?page=1",
		Params: []model.KV{{Key: "page", Value: "1", Enabled: true}},
		Headers: []model.KV{
			{Key: "Content-Type", Value: "application/json", Enabled: true},
			{Key: "X-Note", Value: "it's ok", Enabled: true},
		},
		Body: model.Body{Type: "raw", Lang: "json", Raw: `{"name":"O'Brien"}`},
		Auth: model.Auth{Type: "bearer", Token: "token-123"},
	}
	command, err := Generate(req, GenerateOptions{Shell: "bash", Resolve: false})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, err := Parse(command)
	if err != nil {
		t.Fatalf("%v\n%s", err, command)
	}
	if parsed.Method != "POST" || parsed.URL != req.URL {
		t.Fatalf("parsed %+v", parsed)
	}
	if parsed.Body.Raw != req.Body.Raw {
		t.Fatalf("body %q", parsed.Body.Raw)
	}
	if parsed.Auth.Type != "bearer" || parsed.Auth.Token != "token-123" {
		t.Fatalf("auth %+v", parsed.Auth)
	}
	if headerValue(parsed.Headers, "X-Note") != "it's ok" {
		t.Fatalf("header %+v", parsed.Headers)
	}
}

func FuzzCurlShellQuotingPreservesRequestBody(f *testing.F) {
	f.Add("it's ok", "a\nb 'quote' `backtick` $HOME")
	f.Add("中文", "@file")
	f.Fuzz(func(t *testing.T, header, body string) {
		if len(header)+len(body) > 10000 || strings.ContainsAny(header, "\r\n\x00") ||
			strings.ContainsAny(body, "\r\x00") || strings.TrimSpace(header) != header || body == "" {
			t.Skip()
		}
		req := model.Request{Method: "POST", URL: "https://example.test/",
			Headers: []model.KV{{Key: "X-Note", Value: header, Enabled: true}},
			Body:    model.Body{Type: "raw", Raw: body, Lang: "text"}}
		text, err := Generate(req, GenerateOptions{Shell: "bash"})
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := Parse(text)
		if err != nil || got.Body.Raw != body || headerValue(got.Headers, "X-Note") != header {
			t.Fatalf("cURL round trip changed values, request=%+v err=%v", got, err)
		}
	})
}

func TestCurlAuthModesDoNotDowngradeToBasic(t *testing.T) {
	for _, flag := range []string{"--negotiate", "--anyauth"} {
		r, warnings, err := Parse("curl https://example.invalid/ --user 'u:p' " + flag)
		if err != nil || r.Auth.Type != "none" || len(warnings) == 0 {
			t.Fatalf("unsupported mode %s: auth = %+v, warnings %v, err %v", flag, r.Auth, warnings, err)
		}
	}
	for _, auth := range []model.Auth{
		{Type: "digest", Username: "alice", Password: "secret"},
		{Type: "ntlm", Username: "DOMAIN\\alice", Password: "secret"},
		{Type: "awsv4", Username: "awskey", Password: "secret", Token: "session", Region: "us-east-1", Service: "s3"},
	} {
		text, err := Generate(model.Request{Method: "GET", URL: "https://example.invalid", Auth: auth}, GenerateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		r, warnings, err := Parse(text)
		if err != nil || r.Auth != auth || len(warnings) != 0 {
			t.Fatalf("auth did not survive cURL conversion: %+v, warnings %v, err %v", r.Auth, warnings, err)
		}
	}
}

func TestGenerateResolve(t *testing.T) {
	req := model.Request{
		Method: "GET",
		URL:    "{{host}}/users",
		Auth:   model.Auth{Type: "basic", Username: "{{user}}", Password: "pw"},
	}
	cmd, err := Generate(req, GenerateOptions{
		Resolve: true,
		Scope:   vars.Scope{Env: map[string]string{"host": "https://example.com", "user": "ada"}},
		Shell:   "bash",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmd, "https://example.com/users") || !strings.Contains(cmd, "ada:pw") {
		t.Fatalf("command:\n%s", cmd)
	}
}

func TestGenerateCmd(t *testing.T) {
	req := model.Request{Method: "GET", URL: "https://example.com/a?b=1&c=2"}
	cmd, err := Generate(req, GenerateOptions{Shell: "cmd"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmd, `"https://example.com/a?b=1&c=2"`) {
		t.Fatalf("command:\n%s", cmd)
	}
	parsed, _, err := Parse(cmd)
	if err != nil || parsed.URL != req.URL {
		t.Fatalf("parse cmd: %v %+v", err, parsed)
	}
}

func FuzzCurlFormStringAndCmdQuoting(f *testing.F) {
	f.Add("@literal", `C:\temp\`)
	f.Add("<not-a-file", `say "hi" \`)
	f.Fuzz(func(t *testing.T, formVal, cmdVal string) {
		if strings.ContainsAny(formVal+cmdVal, "\x00\r\n") {
			return
		}
		// 1. formdata text starting with @ or < stays Kind="text" via --form-string
		req := model.Request{
			Method: "POST",
			URL:    "https://example.test/upload",
			Body: model.Body{
				Type:     "formdata",
				FormData: []model.KV{{Key: "note", Value: formVal, Kind: "text", Enabled: true}},
			},
		}
		generated, err := Generate(req, GenerateOptions{Shell: "bash"})
		if err != nil {
			t.Fatal(err)
		}
		parsed, _, err := Parse(generated)
		if err != nil {
			t.Fatalf("Parse failed: %v\ncmd:\n%s", err, generated)
		}
		if parsed.Body.Type != "formdata" || len(parsed.Body.FormData) != 1 ||
			parsed.Body.FormData[0].Kind != "text" || parsed.Body.FormData[0].Value != formVal {
			t.Fatalf("formdata text corrupted: got %+v, want text %q\ncmd:\n%s", parsed.Body.FormData, formVal, generated)
		}
		// 2. cmd quoting with quotes and trailing backslashes parses cleanly
		cmdReq := model.Request{
			Method: "POST",
			URL:    "https://example.test/cmd",
			Body:   model.Body{Type: "raw", Lang: "text", Raw: cmdVal},
		}
		cmdText, err := Generate(cmdReq, GenerateOptions{Shell: "cmd"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := Parse(cmdText); err != nil {
			t.Fatalf("cmd roundtrip failed to tokenize: %v\ncmd:\n%s", err, cmdText)
		}
	})
}
