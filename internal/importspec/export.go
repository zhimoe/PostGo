package importspec

import (
	"cmp"
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"postgo/internal/model"
	"postgo/internal/query"
)

var (
	postgoTemplate       = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)
	openAPIPathParameter = regexp.MustCompile(`\{([a-zA-Z0-9_.-]+)\}`)
)

type OpenAPIExport struct {
	Content  string   `json:"content"`
	Warnings []string `json:"warnings"`
}

// ExportOpenAPI writes OpenAPI 3.1 without resolving workspace credentials.
func ExportOpenAPI(collection model.Collection) (OpenAPIExport, error) {
	var warnings []string
	paths := make(map[string]map[string]object)
	shapes := make(map[string]string)
	security := make(object)
	authByID := model.ItemAuthSnapshot(collection)
	var walk func([]model.Item, string)
	walk = func(items []model.Item, folder string) {
		for _, item := range items {
			if item.Kind == "folder" {
				walk(item.Items, strings.TrimPrefix(folder+" / "+item.Name, " / "))
				continue
			}
			if item.Request == nil {
				continue
			}
			request := *item.Request
			method := strings.ToLower(cmp.Or(request.Method, "GET"))
			if !slices.Contains([]string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}, method) {
				warnings = append(warnings, item.Name+" 使用了 OpenAPI 不支持的 HTTP 方法")
				continue
			}
			route, server, err := exportRoute(request.URL)
			if err != nil {
				warnings = append(warnings, item.Name+" 的 URL 无法导出为 OpenAPI")
				continue
			}
			shape := openAPIPathParameter.ReplaceAllString(route, "{}")
			if canonical := shapes[shape]; canonical != "" {
				route = canonical
			} else {
				shapes[shape] = route
			}
			operations := paths[route]
			if operations == nil {
				operations = make(map[string]object)
				paths[route] = operations
			}
			if operations[method] != nil {
				warnings = append(warnings, item.Name+" 与已有操作使用相同的路径和方法")
				continue
			}
			auth := request.Auth
			if auth.Type == "inherit" {
				auth = authByID[item.ID]
			}
			if auth.Type == "" || auth.Type == "none" {
				auth = authFromHeader(request.Headers)
			}
			op := object{"summary": cmp.Or(item.Name, request.Name, request.Method+" "+route),
				"responses": object{"default": object{"description": "Response"}}}
			if server != nil {
				op["servers"] = []object{server}
			}
			if folder != "" {
				op["tags"] = []string{folder}
			}
			if request.Description != "" {
				op["description"] = request.Description
			}
			if key := exportSecurity(security, auth); key != "" {
				op["security"] = []map[string][]string{{key: {}}}
			}
			if fields := exportParameters(request, route, auth); len(fields) > 0 {
				op["parameters"] = fields
			}
			if body := exportBody(request, auth); body != nil {
				op["requestBody"] = body
			}
			operations[method] = op
		}
	}
	walk(collection.Items, "")
	if len(paths) == 0 {
		return OpenAPIExport{Warnings: warnings}, errors.New("集合中没有可导出的 OpenAPI 操作")
	}
	info := object{"title": cmp.Or(collection.Name, "PostGo collection"), "version": "1.0.0"}
	if collection.Description != "" {
		info["description"] = collection.Description
	}
	result := object{"openapi": "3.1.0", "info": info, "paths": paths}
	if len(security) > 0 {
		result["components"] = object{"securitySchemes": security}
	}
	content, err := json.Marshal(result, json.Deterministic(true), jsontext.WithIndent("  "))
	return OpenAPIExport{Content: string(content), Warnings: warnings}, err
}

func exportRoute(raw string) (string, object, error) {
	raw, _, _ = strings.Cut(strings.TrimSpace(raw), "#")
	raw, _, _ = strings.Cut(raw, "?")
	if raw == "" {
		return "", nil, errors.New("URL 为空")
	}
	raw = postgoTemplate.ReplaceAllString(raw, "{$1}")
	var base, path string
	if scheme, rest, absolute := strings.Cut(raw, "://"); absolute && !strings.Contains(scheme, "/") {
		scheme = strings.ToLower(scheme)
		if scheme != "https" && scheme != "http" {
			return "", nil, errors.New("不支持的 URL 协议")
		}
		host, suffix, _ := strings.Cut(rest, "/")
		if _, address, hasUser := strings.CutLast(host, "@"); hasUser {
			host = address
		}
		base, path = scheme+"://"+host, "/"+suffix
		testAddress := openAPIPathParameter.ReplaceAllString(base, "example.invalid")
		if u, err := url.Parse(testAddress); err != nil || u.Hostname() == "" {
			return "", nil, errors.New("URL 主机无效")
		}
	} else if strings.HasPrefix(raw, "{") {
		base, path, _ = strings.Cut(raw, "/")
		if !openAPIPathParameter.MatchString(base) {
			return "", nil, errors.New("服务地址模板无效")
		}
		path = "/" + path
	} else if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		path = raw
	} else {
		return exportRoute("http://" + raw)
	}
	unresolved := openAPIPathParameter.ReplaceAllString(path, "")
	if strings.ContainsAny(unresolved, "{}") || strings.ContainsFunc(unresolved, unicode.IsSpace) {
		return "", nil, errors.New("URL 路径模板无效")
	}
	if base == "" {
		return path, nil, nil
	}
	server := object{"url": base}
	parameters := make(object)
	for _, m := range openAPIPathParameter.FindAllStringSubmatch(base, -1) {
		fallback := "example.invalid"
		if base == m[0] {
			fallback = "https://example.invalid"
		}
		parameters[m[1]] = object{"default": fallback}
	}
	if len(parameters) != 0 {
		server["variables"] = parameters
	}
	return path, server, nil
}

func authFromHeader(headers []model.KV) model.Auth {
	for _, header := range headers {
		if header.Enabled && strings.EqualFold(header.Key, "Authorization") {
			switch prefix, _, _ := strings.Cut(header.Value, " "); strings.ToLower(prefix) {
			case "bearer", "basic":
				return model.Auth{Type: strings.ToLower(prefix)}
			default:
				return model.Auth{Type: "apikey", In: "header", Key: "Authorization"}
			}
		}
	}
	return model.Auth{}
}

func exportSecurity(schemes object, auth model.Auth) string {
	switch auth.Type {
	case "basic", "bearer", "digest", "ntlm":
		schemes[auth.Type] = object{"type": "http", "scheme": auth.Type}
		return auth.Type
	case "awsv4":
		digest := sha256.Sum256([]byte(auth.Region + "\x00" + auth.Service))
		key := fmt.Sprintf("awsV4_%x", digest[:8])
		schemes[key] = object{"type": "http", "scheme": "AWS4-HMAC-SHA256",
			"x-postgo-region": auth.Region, "x-postgo-service": auth.Service}
		return key
	case "apikey":
		if auth.Key == "" {
			return ""
		}
		where := cmp.Or(auth.In, "header")
		digest := sha256.Sum256([]byte(where + "\x00" + auth.Key))
		key := fmt.Sprintf("apiKey_%x", digest[:8])
		schemes[key] = object{"type": "apiKey", "name": auth.Key, "in": where}
		return key
	}
	return ""
}

func exportParameters(request model.Request, route string, auth model.Auth) []object {
	var parameters []object
	seenPath := make(map[string]bool)
	for _, match := range openAPIPathParameter.FindAllStringSubmatch(route, -1) {
		key := match[1]
		if !seenPath[key] {
			seenPath[key] = true
			parameters = append(parameters, object{"name": key, "in": "path", "required": true, "schema": object{"type": "string"}})
		}
	}
	params := query.Parse(query.Build(request.URL, request.Params, nil))
	for _, group := range []struct {
		where string
		rows  []model.KV
	}{{"query", params}, {"header", request.Headers}} {
		var keys []string
		rows := make(map[string][]model.KV)
		for _, row := range group.rows {
			key := row.Key
			if group.where == "header" {
				key = strings.ToLower(key)
				if slices.Contains([]string{"content-type", "accept", "authorization", "host", "content-length", "transfer-encoding"}, key) {
					continue
				}
			}
			if key == "" || !row.Enabled || (auth.Type == "apikey" && strings.EqualFold(auth.Key, key) && cmp.Or(auth.In, "header") == group.where) {
				continue
			}
			if len(rows[key]) == 0 {
				keys = append(keys, key)
			}
			rows[key] = append(rows[key], row)
		}
		for _, key := range keys {
			grouped := rows[key]
			param := object{"name": grouped[0].Key, "in": group.where}
			schema := object{"type": "string"}
			var examples []string
			if !model.IsSensitiveName(key) {
				for _, row := range grouped {
					examples = append(examples, row.Value)
				}
			}
			if len(grouped) > 1 {
				schema = object{"type": "array", "items": schema}
				if len(examples) > 0 {
					param["example"] = examples
				}
			} else if len(examples) > 0 {
				param["example"] = examples[0]
			}
			param["schema"] = schema
			parameters = append(parameters, param)
		}
	}
	return parameters
}

func exportBody(request model.Request, auth model.Auth) object {
	var media string
	content := object{}
	switch request.Body.Type {
	case "raw":
		media = ""
		for _, header := range request.Headers {
			if header.Enabled && strings.EqualFold(header.Key, "Content-Type") {
				media = strings.TrimSpace(header.Value)
				break
			}
		}
		if media == "" {
			switch request.Body.Lang {
			case "json":
				media = "application/json"
			case "xml":
				media = "application/xml"
			case "html":
				media = "text/html"
			default:
				media = "text/plain"
			}
		}
		if language(media) == "json" {
			entry := model.HistoryEntry{Request: request}
			model.RedactHistoryAuth(&entry, auth)
			if raw := jsontext.Value(entry.Request.Body.Raw); raw.IsValid() {
				content["example"] = raw
			}
			content["schema"] = object{}
		} else {
			content["schema"] = object{"type": "string"}
		}
	case "urlencoded", "formdata":
		media = "application/x-www-form-urlencoded"
		rows := request.Body.URLEncoded
		if request.Body.Type == "formdata" {
			media, rows = "multipart/form-data", request.Body.FormData
		}
		properties := make(object)
		for _, row := range rows {
			if row.Enabled && row.Key != "" {
				prop := object{"type": "string"}
				if row.Kind == "file" {
					prop["format"] = "binary"
				}
				properties[row.Key] = prop
			}
		}
		content["schema"] = object{"type": "object", "properties": properties}
	case "binary":
		media = "application/octet-stream"
		content["schema"] = object{"type": "string", "format": "binary"}
	case "graphql":
		media = "application/json"
		content["schema"] = object{"type": "object", "properties": object{
			"query": object{"type": "string"}, "variables": object{"type": "object"},
		}}
	default:
		return nil
	}
	return object{"content": object{media: content}}
}
