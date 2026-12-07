package curl

import (
	"errors"
	"postgo/internal/query"
	"strconv"
	"strings"

	"postgo/internal/model"
	"postgo/internal/vars"
)

// GenerateOptions shape a cURL command.
type GenerateOptions struct {
	Scope    vars.Scope
	Resolve  bool
	Defaults bool
	Shell    string // bash, cmd, powershell
	Follow   bool
	Insecure bool
}

// Generate writes a shell-safe cURL command for req.
func Generate(req model.Request, opts GenerateOptions) (string, error) {
	shell := strings.ToLower(opts.Shell)
	if shell == "" {
		shell = "bash"
	}
	quote := quoteFor(shell)
	arg := func(flag, value string) string { return flag + " " + quote(value) }

	resolve := func(s string) string {
		if !opts.Resolve {
			return s
		}
		out, _ := vars.Resolve(s, opts.Scope)
		return out
	}
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return "", errors.New("请求 URL 不能为空")
	}
	if opts.Resolve {
		rawURL = query.Build(rawURL, req.Params, resolve)
	} else {
		rawURL = query.Build(rawURL, req.Params, nil)
	}
	if !strings.Contains(rawURL, "://") && !strings.HasPrefix(rawURL, "{{") {
		rawURL = "http://" + rawURL
	}

	headers := make([]model.KV, 0, len(req.Headers)+2)
	for _, h := range req.Headers {
		if !h.Enabled || strings.TrimSpace(h.Key) == "" {
			continue
		}
		name := resolve(h.Key)
		if strings.EqualFold(name, "content-length") || strings.EqualFold(name, "transfer-encoding") ||
			strings.EqualFold(name, "accept-encoding") {
			continue
		}
		headers = append(headers, model.KV{Key: name, Value: resolve(h.Value), Enabled: true})
	}
	hasHeader := func(name string) bool {
		for _, h := range headers {
			if strings.EqualFold(h.Key, name) {
				return true
			}
		}
		return false
	}
	setHeader := func(name, value string) {
		if !hasHeader(name) {
			headers = append(headers, model.KV{Key: name, Value: value, Enabled: true})
		}
	}

	auth := req.Auth
	userArg := ""
	switch auth.Type {
	case "basic", "digest", "ntlm":
		if !hasHeader("Authorization") {
			userArg = resolve(auth.Username) + ":" + resolve(auth.Password)
		}
	case "awsv4":
		if !hasHeader("Authorization") {
			userArg = resolve(auth.Username) + ":" + resolve(auth.Password)
			if auth.Token != "" {
				setHeader("X-Amz-Security-Token", resolve(auth.Token))
			}
		}
	case "bearer":
		if !hasHeader("Authorization") {
			setHeader("Authorization", "Bearer "+resolve(auth.Token))
		}
	case "apikey":
		key := resolve(auth.Key)
		value := resolve(auth.Value)
		if key != "" {
			if auth.In == "query" {
				rawURL = query.Set(rawURL, key, value, !opts.Resolve)
			} else {
				setHeader(key, value)
			}
		}
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = "GET"
	}

	var bodyArgs []string
	switch req.Body.Type {
	case "", "none":
	case "raw":
		raw := resolve(req.Body.Raw)
		if raw != "" {
			bodyArgs = append(bodyArgs, arg("--data-raw", raw))
		}
		setHeader("Content-Type", contentTypeOf(req.Body.Lang))
	case "urlencoded":
		for _, kv := range req.Body.URLEncoded {
			if !kv.Enabled || kv.Key == "" {
				continue
			}
			bodyArgs = append(bodyArgs, arg("--data-urlencode", resolve(kv.Key)+"="+resolve(kv.Value)))
		}
		setHeader("Content-Type", "application/x-www-form-urlencoded")
	case "formdata":
		for _, kv := range req.Body.FormData {
			if !kv.Enabled || kv.Key == "" {
				continue
			}
			value := resolve(kv.Value)
			switch kv.Kind {
			case "file":
				bodyArgs = append(bodyArgs, arg("-F", resolve(kv.Key)+"=@"+value))
			case "file-text":
				bodyArgs = append(bodyArgs, arg("-F", resolve(kv.Key)+"=<"+value))
			default:
				if strings.HasPrefix(value, "@") || strings.HasPrefix(value, "<") {
					bodyArgs = append(bodyArgs, arg("--form-string", resolve(kv.Key)+"="+value))
				} else {
					bodyArgs = append(bodyArgs, arg("-F", resolve(kv.Key)+"="+value))
				}
			}
		}
	case "binary":
		if req.Body.File != "" {
			if req.Body.FileMode == "template" {
				return "", errors.New("cURL 无法表示需要展开变量的请求体文件")
			}
			bodyArgs = append(bodyArgs, arg("--data-binary", "@"+resolve(req.Body.File)))
			setHeader("Content-Type", "application/octet-stream")
		}
	case "curl-data":
		for _, part := range req.Body.Data {
			flag, value := "--data-raw", resolve(part.Text)
			switch part.Mode {
			case "binary":
				flag, value = "--data-binary", "@"+resolve(part.Path)
			case "data":
				flag, value = "--data", "@"+resolve(part.Path)
			case "urlencoded":
				flag, value = "--data-urlencode", value+"@"+resolve(part.Path)
			}
			bodyArgs = append(bodyArgs, arg(flag, value))
		}
		if req.Body.DataInQuery {
			bodyArgs = append(bodyArgs, "--get")
		}
	case "graphql":
		data, err := model.GraphQLPayload(req.Body.GraphQL, resolve)
		if err != nil {
			if opts.Resolve || !strings.Contains(req.Body.GraphQL.Variables, "{{") {
				return "", err
			}
			encoded, _ := model.GraphQLPayload(model.GraphQLBody{Query: req.Body.GraphQL.Query}, resolve)
			data = []byte(strings.TrimSuffix(string(encoded), "}") + `,"variables":` + req.Body.GraphQL.Variables + "}")
		}
		bodyArgs = append(bodyArgs, arg("--data-raw", string(data)))
		setHeader("Content-Type", "application/json")
	}
	if method == "HEAD" {
		bodyArgs = nil
	}

	var args []string
	if method != "GET" && method != "HEAD" {
		args = append(args, arg("--request", method))
	}
	if method == "GET" && len(bodyArgs) > 0 {
		args = append(args, arg("--request", "GET"))
	}
	if method == "HEAD" {
		args = append(args, "--head")
	}
	if opts.Defaults {
		setHeader("Accept", "*/*")
	}
	for _, h := range headers {
		args = append(args, arg("-H", h.Key+": "+h.Value))
	}
	if userArg != "" {
		if auth.Type == "digest" {
			args = append(args, "--digest")
		} else if auth.Type == "ntlm" {
			args = append(args, "--ntlm")
		} else if auth.Type == "awsv4" {
			args = append(args, arg("--aws-sigv4", "aws:amz:"+resolve(auth.Region)+":"+resolve(auth.Service)))
		}
		args = append(args, arg("--user", userArg))
	}
	if opts.Follow {
		args = append(args, "--location")
	}
	if opts.Insecure {
		args = append(args, "--insecure")
	}
	if req.Settings.TimeoutMs > 0 {
		seconds := float64(req.Settings.TimeoutMs) / 1000
		args = append(args, arg("--max-time", strconv.FormatFloat(seconds, 'f', -1, 64)))
	}
	if opts.Defaults {
		args = append(args, "--compressed")
	}
	args = append(args, bodyArgs...)

	continuation := " \\"
	switch shell {
	case "cmd":
		continuation = " ^"
	case "powershell":
		continuation = " `"
	}
	var b strings.Builder
	b.WriteString("curl ")
	b.WriteString(quote(rawURL))
	for _, a := range args {
		b.WriteString(continuation)
		b.WriteString("\n  ")
		b.WriteString(a)
	}
	return b.String(), nil
}

func contentTypeOf(lang string) string {
	switch lang {
	case "json":
		return "application/json"
	case "xml":
		return "application/xml"
	case "html":
		return "text/html"
	case "javascript":
		return "application/javascript"
	}
	return "text/plain"
}

func quoteFor(shell string) func(string) string {
	switch strings.ToLower(shell) {
	case "cmd":
		return func(s string) string {
			var b strings.Builder
			b.WriteByte('"')
			slashes := 0
			for i := range len(s) {
				switch s[i] {
				case '\\':
					slashes++
				case '"':
					for range slashes*2 + 1 {
						b.WriteByte('\\')
					}
					b.WriteByte('"')
					slashes = 0
				default:
					for range slashes {
						b.WriteByte('\\')
					}
					b.WriteByte(s[i])
					slashes = 0
				}
			}
			for range slashes * 2 {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			return b.String()
		}
	case "powershell":
		return func(s string) string {
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		}
	default:
		return func(s string) string {
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
}
