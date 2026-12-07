// Package curl imports and generates cURL commands.
package curl

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"net/url"

	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/query"
)

type parsed struct {
	method     string
	urls       []string
	headers    []model.KV
	datas      []model.DataPart
	forms      []model.KV
	cookies    []string
	basicUser  string
	basicPass  string
	hasBasic   bool
	authMode   string
	awsRegion  string
	awsService string
	follow     *bool
	insecure   *bool
	head       bool
	get        bool
	jsonBody   bool
	uploadFile string
	maxTimeMs  int
	warnings   []string
}

// Parse turns a cURL command into a request. It is forgiving about flags
// that do not change the request, and returns warnings for them.
func Parse(input string) (model.Request, []string, error) {
	input = cleanCommand(input)
	tokens, err := tokenize(input)
	if err != nil {
		return model.Request{}, nil, err
	}
	start := -1
	for i, tok := range tokens {
		base := strings.ToLower(path.Base(strings.ReplaceAll(tok, `\`, "/")))
		if base == "curl" || base == "curl.exe" {
			start = i
			break
		}
	}
	if start < 0 {
		return model.Request{}, nil, errors.New("未找到 curl 命令，请粘贴以 curl 开头的命令")
	}
	args := tokens[start+1:]
	p := &parsed{}
	if err := p.args(args); err != nil {
		return model.Request{}, p.warnings, err
	}
	if len(p.cookies) > 0 {
		all := append([]string{}, p.cookies...)
		if existing := headerValue(p.headers, "Cookie"); existing != "" {
			all = append([]string{existing}, all...)
		}
		p.headers = removeHeader(p.headers, "Cookie")
		p.headers = append(p.headers, model.KV{
			ID: idgen.New("h_"), Key: "Cookie", Value: strings.Join(all, "; "), Enabled: true,
		})
	}
	if len(p.urls) == 0 {
		return model.Request{}, p.warnings, errors.New("cURL 命令中没有 URL")
	}
	if len(p.urls) > 1 {
		p.warn("cURL 命令包含多个 URL，只导入了第一个")
	}
	rawURL := strings.TrimSpace(p.urls[0])
	body := p.body(rawURL) // -G moves data into the query string.
	rawURL = strings.TrimSpace(p.urls[0])

	method := p.finalMethod()
	req := model.Request{
		Name:     requestName(method, rawURL),
		Method:   method,
		URL:      rawURL,
		Params:   query.Parse(rawURL),
		Headers:  p.headers,
		Body:     body,
		Auth:     model.Auth{Type: "none"},
		Settings: model.RequestSettings{},
	}
	if req.Params == nil {
		req.Params = []model.KV{}
	}
	if req.Headers == nil {
		req.Headers = []model.KV{}
	}
	if p.hasBasic && p.authMode != "unsupported" && headerValue(req.Headers, "Authorization") == "" {
		req.Auth = model.Auth{Type: "basic", Username: p.basicUser, Password: p.basicPass}
		if p.authMode != "" {
			req.Auth.Type = p.authMode
		}
		if p.authMode == "awsv4" {
			req.Auth.Region, req.Auth.Service = p.awsRegion, p.awsService
			req.Auth.Token = headerValue(req.Headers, "X-Amz-Security-Token")
			req.Headers = removeHeader(req.Headers, "X-Amz-Security-Token")
		}
	}
	if p.follow != nil {
		req.Settings.FollowRedirects = p.follow
	}
	if p.insecure != nil && *p.insecure {
		verify := false
		req.Settings.VerifyTLS = &verify
	}
	if p.maxTimeMs > 0 {
		req.Settings.TimeoutMs = p.maxTimeMs
	}
	// Authorization header imported from a copied cURL is shown in the Auth
	// tab when it is a simple scheme.
	authHeader := headerValue(req.Headers, "Authorization")
	if len(authHeader) >= len("bearer ") && strings.EqualFold(authHeader[:len("bearer ")], "bearer ") {
		req.Auth = model.Auth{Type: "bearer", Token: strings.TrimSpace(authHeader[len("bearer "):])}
		req.Headers = removeHeader(req.Headers, "Authorization")
	} else if len(authHeader) >= len("basic ") && strings.EqualFold(authHeader[:len("basic ")], "basic ") && !p.hasBasic {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(authHeader[len("basic "):])); err == nil {
			user, pass, found := strings.Cut(string(decoded), ":")
			if found {
				req.Auth = model.Auth{Type: "basic", Username: user, Password: pass}
				req.Headers = removeHeader(req.Headers, "Authorization")
			}
		}
	}
	return req, p.warnings, nil
}

func (p *parsed) warn(format string, args ...any) {
	p.warnings = append(p.warnings, fmt.Sprintf(format, args...))
}

func (p *parsed) args(args []string) error {
	endOfOptions := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		if !endOfOptions && arg == "--" {
			endOfOptions = true
			continue
		}
		if !endOfOptions && strings.HasPrefix(arg, "--") {
			name, inline, hasInline := strings.Cut(arg, "=")
			value := func() (string, bool) {
				if hasInline {
					return inline, true
				}
				if i+1 < len(args) {
					i++
					return args[i], true
				}
				p.warn("%s 缺少参数值", name)
				return "", false
			}
			switch name {
			case "--request":
				if v, ok := value(); ok {
					p.method = strings.ToUpper(v)
				}
			case "--url":
				if v, ok := value(); ok {
					p.urls = append(p.urls, v)
				}
			case "--header":
				if v, ok := value(); ok {
					p.addHeader(v)
				}
			case "--data", "--data-ascii", "--data-raw", "--data-binary":
				if v, ok := value(); ok {
					p.addData(v, name == "--data-raw", name == "--data-binary")
				}
			case "--data-urlencode":
				if v, ok := value(); ok {
					p.addDataURLEncode(v)
				}
			case "--json":
				if v, ok := value(); ok {
					p.jsonBody = true
					p.addData(v, true, false)
					if headerValue(p.headers, "Content-Type") == "" {
						p.headers = append(p.headers, model.KV{ID: idgen.New("h_"), Key: "Content-Type", Value: "application/json", Enabled: true})
					}
					if headerValue(p.headers, "Accept") == "" {
						p.headers = append(p.headers, model.KV{ID: idgen.New("h_"), Key: "Accept", Value: "application/json", Enabled: true})
					}
				}
			case "--form":
				if v, ok := value(); ok {
					p.addForm(v, false)
				}
			case "--form-string":
				if v, ok := value(); ok {
					p.addForm(v, true)
				}
			case "--user":
				if v, ok := value(); ok {
					user, pass, _ := strings.Cut(v, ":")
					p.basicUser, p.basicPass, p.hasBasic = user, pass, true
				}
			case "--digest":
				p.authMode = "digest"
			case "--basic":
				p.authMode = "basic"
			case "--ntlm":
				p.authMode = "ntlm"
			case "--negotiate", "--anyauth":
				p.authMode = "unsupported"
				p.warn("%s 认证方式暂不支持，请在请求中重新配置认证", name)
			case "--aws-sigv4":
				if setting, ok := value(); ok {
					fields := strings.Split(setting, ":")
					p.authMode = "unsupported"
					if len(fields) == 4 && fields[0] == "aws" && fields[1] == "amz" {
						p.authMode, p.awsRegion, p.awsService = "awsv4", fields[2], fields[3]
					} else {
						p.warn("AWS SigV4 请在请求中填写区域和服务")
					}
				}
			case "--user-agent":
				if v, ok := value(); ok && headerValue(p.headers, "User-Agent") == "" {
					p.addHeader("User-Agent: " + v)
				}
			case "--referer":
				if v, ok := value(); ok && headerValue(p.headers, "Referer") == "" {
					p.addHeader("Referer: " + v)
				}
			case "--cookie":
				if v, ok := value(); ok {
					if strings.Contains(v, "=") {
						p.cookies = append(p.cookies, v)
					} else {
						p.warn("cookie 文件 %q 未导入，请粘贴 cookie 字符串", v)
					}
				}
			case "--cookie-jar":
				_, _ = value()
			case "--upload-file":
				if v, ok := value(); ok {
					p.uploadFile = v
				}
			case "--get":
				p.get = true
			case "--head":
				p.head = true
			case "--location", "--location-trusted":
				t := true
				p.follow = &t
			case "--insecure":
				t := true
				p.insecure = &t
			case "--max-time":
				if v, ok := value(); ok {
					if sec, err := strconv.ParseFloat(v, 64); err == nil {
						p.maxTimeMs = int(sec * 1000)
					}
				}
			case "--compressed", "--silent", "--show-error", "--verbose", "--fail",
				"--fail-with-body", "--include", "--no-progress-meter", "--raw", "--globoff",
				"--tcp-nodelay", "--http1.0", "--http1.1", "--http2", "--http2-prior-knowledge",
				"--ipv4", "--ipv6", "--ssl-reqd", "--tlsv1.2", "--tlsv1.3", "--path-as-is",
				"--http0.9", "--no-buffer",
				"--no-keepalive", "--retry-all-errors", "--netrc":
			case "--proxy", "--proxy-user", "--cacert", "--capath", "--cert", "--key", "--cert-type",
				"--key-type", "--connect-timeout", "--resolve", "--connect-to", "--interface",
				"--dns-servers", "--output", "--remote-name", "--retry", "--retry-delay",
				"--retry-max-time", "--max-redirs", "--limit-rate", "--write-out", "--trace",
				"--trace-ascii", "--config", "--netrc-file", "--unix-socket",
				"--proto", "--proto-redir", "--request-target":
				if v, ok := value(); ok && v == "" {
					continue
				}
				p.warn("%s 已忽略（请在 PostGo 设置中配置代理、证书或超时）", name)
			default:
				p.warn("未知参数 %s 已忽略", name)
			}
			continue
		}
		if !endOfOptions && strings.HasPrefix(arg, "-") && arg != "-" {
			short := arg[1:]
			for j := 0; j < len(short); j++ {
				c := short[j]
				needValue := strings.ContainsRune("XHdFuAebTowmxcCU", rune(c))
				if !needValue {
					p.shortFlag(c)
					continue
				}
				v := short[j+1:]
				if v == "" {
					if i+1 < len(args) {
						i++
						v = args[i]
					} else {
						p.warn("-%c 缺少参数值", c)
						break
					}
				}
				p.shortValue(c, v)
				break
			}
			continue
		}
		p.urls = append(p.urls, arg)
	}
	return nil
}

func (p *parsed) shortFlag(c byte) {
	switch c {
	case 'G':
		p.get = true
	case 'I':
		p.head = true
	case 'L':
		t := true
		p.follow = &t
	case 'k':
		t := true
		p.insecure = &t
	case 's', 'S', 'v', 'i', 'g', 'N', 'f', 'j', '0', '1', '2', '3', '4', '6', 'q':
		// Silence, verbosity, includes, HTTP version: no effect on the request.
	default:
		p.warn("未知参数 -%c 已忽略", c)
	}
}

func (p *parsed) shortValue(c byte, v string) {
	switch c {
	case 'X':
		p.method = strings.ToUpper(v)
	case 'H':
		p.addHeader(v)
	case 'd':
		p.addData(v, false, false)
	case 'F':
		p.addForm(v, false)
	case 'u':
		user, pass, _ := strings.Cut(v, ":")
		p.basicUser, p.basicPass, p.hasBasic = user, pass, true
	case 'A':
		if headerValue(p.headers, "User-Agent") == "" {
			p.addHeader("User-Agent: " + v)
		}
	case 'e':
		if headerValue(p.headers, "Referer") == "" {
			p.addHeader("Referer: " + v)
		}
	case 'b':
		if strings.Contains(v, "=") {
			p.cookies = append(p.cookies, v)
		} else {
			p.warn("cookie 文件 %q 未导入，请粘贴 cookie 字符串", v)
		}
	case 'T':
		p.uploadFile = v
	case 'm':
		if sec, err := strconv.ParseFloat(v, 64); err == nil {
			p.maxTimeMs = int(sec * 1000)
		}
	case 'o', 'w', 'x', 'C', 'U', 'c':
		if c == 'x' {
			p.warn("-x 代理已忽略（请在 PostGo 设置中配置代理）")
		}
	default:
		p.warn("未知参数 -%c 已忽略", c)
	}
}

func (p *parsed) addHeader(raw string) {
	raw = strings.TrimSpace(raw)
	name, value, ok := strings.Cut(raw, ":")
	if !ok {
		if header, empty := strings.CutSuffix(raw, ";"); empty {
			name, value, ok = header, "", true
		}
	}
	if !ok || strings.TrimSpace(name) == "" {
		p.warn("请求头 %q 格式无效", raw)
		return
	}
	p.headers = append(p.headers, model.KV{
		ID:      idgen.New("h_"),
		Key:     strings.TrimSpace(name),
		Value:   strings.TrimSpace(value),
		Enabled: true,
	})
}

func (p *parsed) addData(raw string, rawMode, binary bool) {
	if file, ok := strings.CutPrefix(raw, "@"); ok && !rawMode {
		mode := "data"
		if binary {
			mode = "binary"
		}
		p.datas = append(p.datas, model.DataPart{Path: file, Mode: mode})
		return
	}
	p.datas = append(p.datas, model.DataPart{Text: raw})
}

func (p *parsed) addDataURLEncode(raw string) {
	value := raw
	switch {
	case strings.HasPrefix(raw, "="):
		value = url.QueryEscape(strings.TrimPrefix(raw, "="))
	case strings.Contains(raw, "="):
		name, content, _ := strings.Cut(raw, "=")
		value = name + "=" + url.QueryEscape(content)
	case strings.Contains(raw, "@"):
		name, file, _ := strings.Cut(raw, "@")
		p.datas = append(p.datas, model.DataPart{Text: name, Path: file, Mode: "urlencoded"})
		return
	default:
		value = url.QueryEscape(raw)
	}
	p.datas = append(p.datas, model.DataPart{Text: value})
}

func (p *parsed) addForm(raw string, literal bool) {
	name, value, ok := strings.Cut(raw, "=")
	if !ok {
		p.warn("form 字段 %q 格式无效", raw)
		return
	}
	kv := model.KV{ID: idgen.New("f_"), Key: name, Value: value, Enabled: true, Kind: "text"}
	if !literal && strings.HasPrefix(value, "@") {
		file := strings.TrimPrefix(value, "@")
		if semi := strings.Index(file, ";"); semi >= 0 {
			file = file[:semi]
		}
		kv.Kind = "file"
		kv.Value = file
	} else if !literal && strings.HasPrefix(value, "<") {
		kv.Kind = "file-text"
		kv.Value = strings.TrimSpace(strings.TrimPrefix(value, "<"))
	}
	p.forms = append(p.forms, kv)
}

func (p *parsed) finalMethod() string {
	if p.method != "" {
		return strings.ToUpper(p.method)
	}
	if p.head {
		return "HEAD"
	}
	if p.uploadFile != "" {
		return "PUT"
	}
	if p.get {
		return "GET"
	}
	if len(p.datas) > 0 || len(p.forms) > 0 || p.jsonBody {
		return "POST"
	}
	return "GET"
}

func (p *parsed) body(rawURL string) model.Body {
	body := model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}}
	if p.uploadFile != "" {
		body.Type = "binary"
		body.File = p.uploadFile
		return body
	}
	if len(p.forms) > 0 {
		body.Type = "formdata"
		body.FormData = p.forms
		return body
	}
	if len(p.datas) > 0 {
		var parts []string
		for _, d := range p.datas {
			if d.Mode != "" {
				if len(p.datas) == 1 && d.Mode == "binary" && !p.get {
					body.Type, body.File, body.FileMode = "binary", d.Path, "curl-binary"
					return body
				}
				body.Type, body.Data, body.DataInQuery = "curl-data", p.datas, p.get
				return body
			}
			parts = append(parts, d.Text)
		}
		if p.get {
			if len(parts) > 0 {
				p.urls[0] = query.AppendRaw(rawURL, strings.Join(parts, "&"))
			}
			return body
		}
		data := strings.Join(parts, "&")
		contentType := strings.ToLower(headerValue(p.headers, "Content-Type"))
		if strings.Contains(contentType, "application/x-www-form-urlencoded") && strings.Contains(data, "=") && !p.jsonBody {
			body.Type = "urlencoded"
			body.URLEncoded = parseForm(data)
			return body
		}
		body.Type = "raw"
		body.Raw = data
		switch {
		case p.jsonBody || strings.Contains(contentType, "json"):
			body.Lang = "json"
		case strings.Contains(contentType, "xml"):
			body.Lang = "xml"
		case strings.Contains(contentType, "html"):
			body.Lang = "html"
		case strings.Contains(contentType, "javascript"):
			body.Lang = "javascript"
		case contentType == "" && json.Valid([]byte(data)):
			body.Lang = "json"
		default:
			body.Lang = "text"
			if contentType == "" {
				p.headers = append(p.headers, model.KV{
					ID: idgen.New("h_"), Key: "Content-Type",
					Value: "application/x-www-form-urlencoded", Enabled: true,
				})
			}
		}
		return body
	}
	return body
}

func parseForm(data string) []model.KV {
	rows := []model.KV{}
	for _, pair := range strings.Split(data, "&") {
		if pair == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if decoded, err := url.QueryUnescape(value); err == nil {
			value = decoded
		}
		rows = append(rows, model.KV{ID: idgen.New("f_"), Key: key, Value: value, Enabled: true})
	}
	return rows
}

func headerValue(headers []model.KV, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) && h.Enabled {
			return h.Value
		}
	}
	return ""
}

func removeHeader(headers []model.KV, name string) []model.KV {
	out := headers[:0]
	for _, h := range headers {
		if !strings.EqualFold(h.Key, name) {
			out = append(out, h)
		}
	}
	return out
}

func requestName(method, rawURL string) string {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = "GET"
	}
	u, err := url.Parse(rawURL)
	name := rawURL
	if err == nil {
		name = u.Path
		if name == "" {
			name = "/"
		}
		if u.Host != "" {
			name = u.Host + name
		}
	}
	if runes := []rune(name); len(runes) > 80 {
		name = string(runes[:80])
	}
	return method + " " + name
}

// cleanCommand normalizes prompts and line continuations.
func cleanCommand(input string) string {
	input = strings.TrimPrefix(input, "\uFEFF")
	input = strings.ReplaceAll(input, "\r\n", "\n")
	input = strings.ReplaceAll(input, "\r", "\n")
	input = strings.TrimSpace(input)
	for _, prefix := range []string{"$ ", "> ", "PS> "} {
		if strings.HasPrefix(input, prefix) {
			input = strings.TrimPrefix(input, prefix)
			break
		}
	}
	return input
}

// tokenize splits a shell command, honoring quotes and escapes.
func tokenize(input string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	var quote byte
	started := false
	flush := func() {
		if started {
			tokens = append(tokens, cur.String())
			cur.Reset()
			started = false
		}
	}
	for i := 0; i < len(input); i++ {
		c := input[i]
		if quote == 0 {
			if i+1 < len(input) && input[i+1] == '\n' && (c == '\\' || c == '^' || c == '`') {
				i++
				continue
			}
			switch c {
			case ' ', '\t', '\n':
				flush()
			case '\'':
				quote = '\''
				started = true
			case '"':
				quote = '"'
				started = true
			case '`':
				quote = '`'
				started = true
			case '$':
				if i+1 < len(input) && input[i+1] == '\'' {
					quote = 'a'
					i++
					started = true
				} else {
					cur.WriteByte(c)
					started = true
				}
			case '\\':
				if i+1 < len(input) {
					i++
					cur.WriteByte(input[i])
					started = true
				}
			default:
				cur.WriteByte(c)
				started = true
			}
			continue
		}
		switch quote {
		case '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case '"':
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(input) {
				next := input[i+1]
				if next == '\n' {
					i++
				} else if strings.ContainsRune(`"\$`+"`", rune(next)) {
					cur.WriteByte(next)
					i++
				} else {
					cur.WriteByte(c)
				}
			} else {
				cur.WriteByte(c)
			}
		case 'a':
			if c == '\'' {
				quote = 0
			} else if c == '\\' && i+1 < len(input) {
				i++
				switch input[i] {
				case 'n':
					cur.WriteByte('\n')
				case 't':
					cur.WriteByte('\t')
				case 'r':
					cur.WriteByte('\r')
				case '\\', '\'', '"':
					cur.WriteByte(input[i])
				case 'x':
					if i+2 < len(input) {
						if v, err := strconv.ParseUint(input[i+1:i+3], 16, 8); err == nil {
							cur.WriteByte(byte(v))
							i += 2
						}
					}
				default:
					cur.WriteByte(input[i])
				}
			} else {
				cur.WriteByte(c)
			}
		case '`':
			if c == '`' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		}
	}
	if quote != 0 {
		return tokens, errors.New("引号未闭合")
	}
	flush()
	return tokens, nil
}
