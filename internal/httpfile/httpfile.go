// Package httpfile parses and writes IntelliJ-style .http / .rest files.
package httpfile

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/query"
)

var (
	varPattern    = regexp.MustCompile(`^@([A-Za-z0-9_.-]+)\s*=\s*(.*)$`)
	methodPattern = regexp.MustCompile(`^([A-Za-z]+)\s*(.*)$`)
	headerPattern = regexp.MustCompile(`^([^\s:]+)\s*:\s*(.*)$`)
)

var methods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
	"HEAD": true, "OPTIONS": true, "TRACE": true, "CONNECT": true,
}

// Parse reads an .http file. path may be empty when the text is a new,
// unsaved file; relative body files are then resolved against the working
// directory.
func Parse(content, path string) model.HTTPFile {
	content = strings.TrimPrefix(content, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	file := model.HTTPFile{
		Path:     path,
		Content:  content,
		FileVars: map[string]string{},
		Requests: []model.HTTPRequest{},
		Errors:   []string{},
	}
	if path != "" {
		file.Name = filepath.Base(path)
	} else {
		file.Name = "未命名.http"
	}
	lines := strings.Split(content, "\n")

	type section struct {
		start int // 0-based index of first content line
		end   int // exclusive
		title string
	}
	var sections []section
	var preamble [][2]int
	current := section{start: 0}
	foundSeparator := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "###") {
			current.end = i
			if hasRequest(lines[current.start:i]) {
				sections = append(sections, current)
			} else {
				preamble = append(preamble, [2]int{current.start, i})
			}
			foundSeparator = true
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "###"))
			current = section{start: i + 1, end: len(lines), title: title}
		}
	}
	if hasRequest(lines[current.start:current.end]) {
		sections = append(sections, current)
	} else if !foundSeparator && hasRequest(lines) {
		sections = append(sections, section{start: 0, end: len(lines)})
	} else {
		preamble = append(preamble, [2]int{current.start, len(lines)})
	}
	for _, span := range preamble {
		for _, line := range lines[span[0]:span[1]] {
			trimmed := strings.TrimSpace(line)
			if match := varPattern.FindStringSubmatch(trimmed); match != nil {
				v := model.KV{ID: idgen.New("v_"), Key: match[1], Value: strings.TrimSpace(match[2]), Enabled: true}
				upsertVar(&file.Variables, v)
				file.FileVars[v.Key] = v.Value
			}
		}
	}
	if len(sections) == 0 {
		file.Errors = append(file.Errors, "文件中没有找到请求")
	}

	for i, sec := range sections {
		req, vars, errs := parseSection(lines, sec.start, sec.end, sec.title, i, path)
		file.Errors = append(file.Errors, errs...)
		file.Requests = append(file.Requests, req)
		for _, v := range vars {
			upsertVar(&file.Variables, v)
			file.FileVars[v.Key] = v.Value
		}
	}
	return file
}

func hasRequest(lines []string) bool {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") ||
			varPattern.MatchString(trimmed) {
			continue
		}
		return requestLine(trimmed) != nil
	}
	return false
}

type parsedLine struct {
	method string
	url    string
}

func stripHTTPVersion(rawURL string) string {
	for _, suffix := range []string{" HTTP/1.0", " HTTP/1.1", " HTTP/2.0", " HTTP/2", " HTTP/3"} {
		if len(rawURL) > len(suffix) && strings.EqualFold(rawURL[len(rawURL)-len(suffix):], suffix) {
			return strings.TrimSpace(rawURL[:len(rawURL)-len(suffix)])
		}
	}
	return rawURL
}

func requestLine(line string) *parsedLine {
	if match := methodPattern.FindStringSubmatch(line); match != nil {
		method := strings.ToUpper(match[1])
		if methods[method] {
			return &parsedLine{method: method, url: stripHTTPVersion(strings.TrimSpace(match[2]))}
		}
	}
	if strings.Contains(line, "://") || strings.HasPrefix(line, "{{") || strings.HasPrefix(line, "/") {
		return &parsedLine{method: "GET", url: stripHTTPVersion(line)}
	}
	return nil
}

func parseSection(lines []string, start, end int, title string, index int, path string) (model.HTTPRequest, []model.KV, []string) {
	result := model.HTTPRequest{
		Index:     index,
		Name:      title,
		StartLine: start + 1,
		EndLine:   end,
	}
	req := model.Request{
		ID:      fmt.Sprintf("hreq_%d", index),
		Method:  "GET",
		Params:  []model.KV{},
		Headers: []model.KV{},
		Body:    model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}},
		Auth:    model.Auth{Type: "none"},
	}
	var vars []model.KV
	var errs []string
	name := ""
	noRedirect := false
	noCookie := false
	noLog := false
	insecure := false
	timeoutMs := 0

	i := start
	for ; i < end; i++ {
		trimmed := strings.TrimSpace(lines[i])
		switch {
		case trimmed == "":
			continue
		case strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//"):
			comment := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "//"), "#"))
			lower := strings.ToLower(comment)
			switch {
			case strings.HasPrefix(lower, "@name "):
				name = strings.TrimSpace(comment[len("@name "):])
			case lower == "@no-redirect":
				noRedirect = true
			case lower == "@no-cookie-jar":
				noCookie = true
			case lower == "@no-log":
				noLog = true
			case lower == "@insecure":
				insecure = true
			case strings.HasPrefix(lower, "@timeout "):
				timeoutMs = parseTimeout(strings.TrimSpace(comment[len("@timeout "):]))
			}
			continue
		case varPattern.MatchString(trimmed):
			match := varPattern.FindStringSubmatch(trimmed)
			vars = append(vars, model.KV{
				ID: idgen.New("v_"), Key: match[1], Value: strings.TrimSpace(match[2]), Enabled: true,
			})
			continue
		}
		if parsed := requestLine(trimmed); parsed != nil {
			req.Method = parsed.method
			req.URL = parsed.url
			i++
			// Long URLs may continue on the following lines.
			for i < end {
				next := strings.TrimSpace(lines[i])
				if strings.HasPrefix(next, "?") || strings.HasPrefix(next, "&") {
					req.URL += next
					i++
					continue
				}
				break
			}
			// A method line may be followed by its URL on the next line.
			if req.URL == "" && i < end {
				for i < end && strings.TrimSpace(lines[i]) == "" {
					i++
				}
				if i < end {
					req.URL = strings.TrimSpace(lines[i])
					i++
				}
			}
			break
		}
		errs = append(errs, fmt.Sprintf("第 %d 行无法识别：%s", i+1, trimmed))
		break
	}
	if req.URL == "" {
		msg := "未找到请求行"
		if title != "" {
			msg += "（" + title + "）"
		}
		result.Error = msg
		if len(errs) == 0 {
			errs = append(errs, msg)
		}
		result.Request = req
		return result, vars, errs
	}

	bodyStart := -1
	var lastHeader int = -1
	for ; i < end; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			bodyStart = i + 1
			break
		}
		if strings.HasPrefix(trimmed, "<") || strings.HasPrefix(trimmed, ">") {
			bodyStart = i
			break
		}
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && lastHeader >= 0 {
			req.Headers[lastHeader].Value += " " + trimmed
			continue
		}
		match := headerPattern.FindStringSubmatch(trimmed)
		if match == nil {
			bodyStart = i
			break
		}
		req.Headers = append(req.Headers, model.KV{
			ID: idgen.New("h_"), Key: match[1], Value: strings.TrimSpace(match[2]), Enabled: true,
		})
		lastHeader = len(req.Headers) - 1
	}
	if bodyStart < 0 {
		bodyStart = end
	}

	var bodyLines []string
	hasScript := false
	for j := bodyStart; j < end; j++ {
		trimmed := strings.TrimSpace(lines[j])
		if strings.HasPrefix(trimmed, ">") && (strings.Contains(trimmed, "{%") || strings.Contains(trimmed, ".js")) {
			hasScript = true
			break
		}
		bodyLines = append(bodyLines, lines[j])
	}
	for len(bodyLines) > 0 && strings.TrimSpace(bodyLines[0]) == "" {
		bodyLines = bodyLines[1:]
	}
	for len(bodyLines) > 0 && strings.TrimSpace(bodyLines[len(bodyLines)-1]) == "" {
		bodyLines = bodyLines[:len(bodyLines)-1]
	}
	bodyText := strings.Join(bodyLines, "\n")
	if bodyText != "" {
		contentType, params, _ := mime.ParseMediaType(headerValue(req.Headers, "Content-Type"))
		if contentType == "multipart/form-data" && params["boundary"] != "" {
			rows, err := parseMultipart(bodyText, params["boundary"], path)
			if err != nil {
				errs = append(errs, fmt.Sprintf("multipart 请求体无效：%v", err))
			} else {
				req.Body = model.Body{Type: "formdata", FormData: rows}
				for i := range req.Headers {
					if strings.EqualFold(req.Headers[i].Key, "Content-Type") {
						req.Headers[i].Enabled = false
					}
				}
			}
		} else {
			marker := strings.TrimSpace(bodyText)
			mode := ""
			if rest, ok := strings.CutPrefix(marker, "<> "); ok {
				marker, mode = strings.TrimSpace(rest), "template"
			} else if rest, ok := strings.CutPrefix(marker, "< "); ok {
				marker, mode = strings.TrimSpace(rest), "binary"
			}
			if mode != "" && !strings.Contains(marker, "\n") {
				if !filepath.IsAbs(marker) && path != "" && !strings.Contains(marker, "{{") {
					marker = filepath.Join(filepath.Dir(path), marker)
				}
				req.Body = model.Body{Type: "binary", File: marker, FileMode: mode}
				if headerValue(req.Headers, "Content-Type") == "" {
					if ct := contentTypeForPath(marker); ct != "" {
						req.Headers = append(req.Headers, model.KV{ID: idgen.New("h_"), Key: "Content-Type", Value: ct, Enabled: true})
					}
				}
			} else {
				req.Body = model.Body{Type: "raw", Raw: bodyText, Lang: inferLang(bodyText, req.Headers)}
			}
		}
	}
	req.Params = query.Parse(req.URL)
	req.Settings.NoCookieJar = noCookie
	req.Settings.NoLog = noLog
	if noRedirect {
		f := false
		req.Settings.FollowRedirects = &f
	}
	if insecure {
		f := false
		req.Settings.VerifyTLS = &f
	}
	if timeoutMs > 0 {
		req.Settings.TimeoutMs = timeoutMs
	}
	if name == "" {
		name = title
	}
	if name == "" {
		name = requestName(req.Method, req.URL)
	}
	req.Name = name
	result.Name = name
	result.Method = req.Method
	result.URL = req.URL
	result.Request = req
	result.HasScript = hasScript
	result.Error = strings.Join(errs, "；")
	return result, vars, errs
}

func parseMultipart(body, boundary, path string) ([]model.KV, error) {
	reader := multipart.NewReader(strings.NewReader(body+"\n"), boundary)
	var rows []model.KV
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}
		key := part.FormName()
		if key == "" {
			return nil, fmt.Errorf("multipart 字段缺少名称")
		}
		row := model.KV{ID: idgen.New("f_"), Key: key, Value: string(data), Kind: "text", Enabled: true}
		if reference, ok := strings.CutPrefix(strings.TrimSpace(row.Value), "< "); ok && !strings.Contains(reference, "\n") {
			row.Value = strings.TrimSpace(reference)
			if path != "" && !filepath.IsAbs(row.Value) && !strings.Contains(row.Value, "{{") {
				row.Value = filepath.Join(filepath.Dir(path), row.Value)
			}
			row.Kind = "file"
			if part.FileName() == "" {
				row.Kind = "file-text"
			}
		} else if part.FileName() != "" {
			return nil, fmt.Errorf("字段 %q 请使用本地文件引用", key)
		}
		rows = append(rows, row)
	}
}

func parseTimeout(value string) int {
	switch {
	case strings.HasSuffix(value, "ms"):
		n, _ := strconv.Atoi(strings.TrimSuffix(value, "ms"))
		return n
	case strings.HasSuffix(value, "s"):
		seconds, _ := strconv.ParseFloat(strings.TrimSuffix(value, "s"), 64)
		return int(seconds * 1000)
	default:
		n, _ := strconv.Atoi(value)
		return n
	}
}

func upsertVar(vars *[]model.KV, v model.KV) {
	for i := range *vars {
		if (*vars)[i].Key == v.Key {
			(*vars)[i].Value = v.Value
			return
		}
	}
	*vars = append(*vars, v)
}

func headerValue(headers []model.KV, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) && h.Enabled {
			return h.Value
		}
	}
	return ""
}

func inferLang(body string, headers []model.KV) string {
	ct := strings.ToLower(headerValue(headers, "Content-Type"))
	switch {
	case strings.Contains(ct, "json") || json.Valid([]byte(body)):
		return "json"
	case strings.Contains(ct, "xml") || strings.HasPrefix(strings.TrimSpace(body), "<"):
		return "xml"
	case strings.Contains(ct, "html"):
		return "html"
	case strings.Contains(ct, "javascript"):
		return "javascript"
	}
	return "text"
}

func contentTypeForPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return "application/json"
	case ".xml":
		return "application/xml"
	case ".html", ".htm":
		return "text/html"
	case ".js":
		return "application/javascript"
	case ".txt":
		return "text/plain"
	}
	return ""
}

func requestName(method, rawURL string) string {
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

// Generate writes a collection, with its variables and folders, as an .http
// file.
func Generate(collection model.Collection) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", singleLine(collection.Name))
	if collection.Description != "" {
		fmt.Fprintf(&b, "# %s\n", strings.ReplaceAll(collection.Description, "\n", "\n# "))
	}
	b.WriteString("\n")
	for _, v := range collection.Variables {
		if v.Enabled && v.Key != "" {
			fmt.Fprintf(&b, "@%s = %s\n", singleLine(v.Key), singleLine(v.Value))
		}
	}
	if len(collection.Variables) > 0 {
		b.WriteString("\n")
	}
	writeItems(&b, collection, collection.Items, 0, make(map[string]int))
	out := strings.TrimRight(b.String(), "\n") + "\n"
	return out
}

func writeItems(b *strings.Builder, collection model.Collection, items []model.Item, depth int, usedNames map[string]int) {
	for _, item := range items {
		if item.Kind == "folder" {
			indent := strings.Repeat("  ", depth)
			fmt.Fprintf(b, "%s# ══ 文件夹：%s ══\n\n", indent, singleLine(item.Name))
			writeItems(b, collection, item.Items, depth+1, usedNames)
			continue
		}
		if item.Request == nil {
			continue
		}
		request := *item.Request
		request.Auth = model.EffectiveAuth(request.Auth, &collection, item.ID)
		writeRequest(b, request, item.Name, usedNames)
	}
}

func writeRequest(b *strings.Builder, req model.Request, name string, usedNames map[string]int) {
	if name == "" {
		name = req.Name
	}
	if name == "" {
		name = requestName(req.Method, req.URL)
	}
	name = singleLine(name)
	base := slug(name)
	alias := base
	key := strings.ToLower(base)
	suffix := max(2, usedNames[key])
	for usedNames[strings.ToLower(alias)] != 0 {
		alias = fmt.Sprintf("%s_%d", base, suffix)
		suffix++
	}
	usedNames[key] = suffix
	usedNames[strings.ToLower(alias)] = max(2, usedNames[strings.ToLower(alias)])
	fmt.Fprintf(b, "### %s\n", name)
	fmt.Fprintf(b, "# @name %s\n", alias)
	if req.Settings.FollowRedirects != nil && !*req.Settings.FollowRedirects {
		b.WriteString("# @no-redirect\n")
	}
	if req.Settings.NoCookieJar {
		b.WriteString("# @no-cookie-jar\n")
	}
	if req.Settings.NoLog {
		b.WriteString("# @no-log\n")
	}
	if req.Settings.VerifyTLS != nil && !*req.Settings.VerifyTLS {
		b.WriteString("# @insecure\n")
	}
	if req.Settings.TimeoutMs > 0 {
		fmt.Fprintf(b, "# @timeout %d\n", req.Settings.TimeoutMs)
	}
	headers := make([]model.KV, 0, len(req.Headers)+2)
	for _, h := range req.Headers {
		if !h.Enabled || h.Key == "" {
			continue
		}
		if strings.EqualFold(h.Key, "content-length") || strings.EqualFold(h.Key, "transfer-encoding") || req.Body.Type == "formdata" && strings.EqualFold(h.Key, "content-type") {
			continue
		}
		headers = append(headers, h)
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
	method := strings.ToUpper(req.Method)
	if method == "" {
		method = "GET"
	}
	rawURL := query.Build(req.URL, req.Params, nil)
	switch req.Auth.Type {
	case "basic":
		token := base64.StdEncoding.EncodeToString([]byte(req.Auth.Username + ":" + req.Auth.Password))
		setHeader("Authorization", "Basic "+token)
	case "bearer":
		setHeader("Authorization", "Bearer "+req.Auth.Token)
	case "apikey":
		if req.Auth.In == "query" && req.Auth.Key != "" {
			rawURL = query.Set(rawURL, req.Auth.Key, req.Auth.Value, true)
		} else if req.Auth.Key != "" {
			setHeader(req.Auth.Key, req.Auth.Value)
		}
	}
	body := req.Body
	var boundary string
	if body.Type == "urlencoded" {
		setHeader("Content-Type", "application/x-www-form-urlencoded")
	}
	if body.Type == "binary" {
		setHeader("Content-Type", "application/octet-stream")
	}
	if body.Type == "graphql" {
		setHeader("Content-Type", "application/json")
	}
	if body.Type == "raw" && !hasHeader("Content-Type") {
		if ct := contentTypeOf(body.Lang); ct != "" {
			setHeader("Content-Type", ct)
		}
	}
	if body.Type == "formdata" {
		boundary = exportBoundary(body.FormData)
		setHeader("Content-Type", "multipart/form-data; boundary="+boundary)
	}
	fmt.Fprintf(b, "%s %s\n", method, rawURL)
	for _, h := range headers {
		fmt.Fprintf(b, "%s: %s\n", singleLine(h.Key), singleLine(h.Value))
	}
	switch body.Type {
	case "", "none":
		b.WriteString("\n")
	case "raw":
		b.WriteString("\n")
		b.WriteString(body.Raw)
		b.WriteString("\n")
	case "urlencoded":
		b.WriteString("\n")
		var pairs []string
		for _, kv := range body.URLEncoded {
			if kv.Enabled && kv.Key != "" {
				pairs = append(pairs, url.QueryEscape(kv.Key)+"="+url.QueryEscape(kv.Value))
			}
		}
		b.WriteString(strings.Join(pairs, "&"))
		b.WriteString("\n")
	case "formdata":
		b.WriteString("\n")
		for _, kv := range body.FormData {
			if !kv.Enabled || kv.Key == "" {
				continue
			}
			fmt.Fprintf(b, "--%s\n", boundary)

			switch kv.Kind {
			case "file":
				fmt.Fprintf(b, "Content-Disposition: form-data; name=%q; filename=%q\nContent-Type: application/octet-stream\n\n< %s\n", kv.Key, filepath.Base(kv.Value), kv.Value)
			case "file-text":
				fmt.Fprintf(b, "Content-Disposition: form-data; name=%q\n\n< %s\n", kv.Key, kv.Value)
			default:
				fmt.Fprintf(b, "Content-Disposition: form-data; name=%q\n\n%s\n", kv.Key, kv.Value)
			}
		}
		fmt.Fprintf(b, "--%s--\n", boundary)
	case "binary":
		b.WriteString("\n")
		if body.File != "" {
			if body.FileMode == "template" {
				fmt.Fprintf(b, "<> %s\n", body.File)
			} else {
				fmt.Fprintf(b, "< %s\n", body.File)
			}
		}
	case "graphql":
		b.WriteString("\n")
		data, _ := model.GraphQLPayload(body.GraphQL, func(value string) string { return value })
		b.Write(data)
		b.WriteString("\n")
	}
	b.WriteString("\n")
}

func singleLine(text string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(text)
}

func exportBoundary(fields []model.KV) string {
	const base = "PostGoBoundary"
	boundary := base
	for suffix := 2; slices.ContainsFunc(fields, func(field model.KV) bool {
		return field.Enabled && strings.Contains(field.Value, boundary)
	}); suffix++ {
		boundary = fmt.Sprintf("%s%d", base, suffix)
	}
	return boundary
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
	case "text":
		return "text/plain"
	}
	return ""
}

func slug(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "request"
	}
	return out
}
