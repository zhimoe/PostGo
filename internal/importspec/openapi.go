package importspec

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"postgo/internal/model"
)

type object = map[string]any

type specification struct {
	root       object
	collection model.Collection
	variables  map[string]bool
	warnings   []string
}

// OpenAPI imports OpenAPI 3.x or Swagger 2.0 in JSON or YAML.
// Local references are resolved from the document. Imports never fetch remote documents.
func OpenAPI(data []byte) (model.Collection, []string, error) {
	var root object
	var readErr error
	if jsontext.Value(data).IsValid() {
		var value any
		value, readErr = readExactJSON(jsontext.NewDecoder(bytes.NewReader(data)), 0)
		root = asObject(value)
	} else {
		readErr = yaml.Unmarshal(data, &root)
	}
	if readErr != nil {
		return model.Collection{}, nil, fmt.Errorf("OpenAPI 文档无效：%w", readErr)
	}
	v3, v2 := strings.HasPrefix(str(root["openapi"]), "3."), str(root["swagger"]) == "2.0"
	if !v3 && !v2 {
		return model.Collection{}, nil, errors.New("请选择 OpenAPI 3.x 或 Swagger 2.0 文档")
	}
	info := asObject(root["info"])
	s := specification{root: root, collection: newCollection(cmp.Or(str(info["title"]), "OpenAPI 请求")),
		variables: make(map[string]bool)}
	s.collection.Description = str(info["description"])
	paths := asObject(root["paths"])
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		entry := s.resolve(paths[path])
		if !strings.HasPrefix(path, "/") {
			continue
		}
		for _, method := range []string{"get", "head", "post", "put", "patch", "delete", "options", "trace"} {
			if op := asObject(entry[method]); op != nil {
				s.importOperation(path, method, entry, op, v2)
			}
		}
	}
	if len(s.collection.Items) == 0 {
		return model.Collection{}, s.warnings, errors.New("OpenAPI 文档中没有可导入的操作")
	}
	return s.collection, s.warnings, nil
}

const maxExactJSONDepth = 256

// readExactJSON keeps numeric examples as tokens so they are not narrowed to float64.
func readExactJSON(dec *jsontext.Decoder, depth int) (any, error) {
	if depth > maxExactJSONDepth {
		return nil, errors.New("JSON 嵌套过深")
	}
	kind := dec.PeekKind()
	if kind == '0' {
		raw, err := dec.ReadValue()
		return raw.Clone(), err
	}
	token, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch kind {
	case '{':
		out := make(object)
		for dec.PeekKind() != '}' {
			key, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			name := key.String()
			value, err := readExactJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			out[name] = value
		}
		_, err := dec.ReadToken()
		return out, err
	case '[':
		out := []any{}
		for dec.PeekKind() != ']' {
			value, err := readExactJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		_, err := dec.ReadToken()
		return out, err
	case '"':
		return token.String(), nil
	case 't', 'f':
		return token.Bool(), nil
	case 'n':
		return nil, nil
	}
	return nil, errors.New("无效 JSON token")
}

func str(value any) string {
	s, _ := value.(string)
	return s
}

func asObject(value any) object {
	m, _ := value.(map[string]any)
	return m
}

func array(value any) []any {
	a, _ := value.([]any)
	return a
}

func (s *specification) resolve(value any) object {
	for range 16 {
		m := asObject(value)
		ref := str(m["$ref"])
		if ref == "" {
			return m
		}
		pointer, ok := strings.CutPrefix(ref, "#/")
		if !ok {
			return nil
		}
		if unescaped, err := url.PathUnescape(pointer); err == nil {
			pointer = unescaped
		}
		value = s.root
		for token := range strings.SplitSeq(pointer, "/") {
			key := strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
			value = asObject(value)[key]
		}
	}
	return nil
}

func (s *specification) variable(name, value string, enabled bool) string {
	if !s.variables[name] {
		s.variables[name] = true
		s.collection.Variables = append(s.collection.Variables, row(name, value, enabled))
	}
	return "{{" + name + "}}"
}

func (s *specification) base(path, op object, v2 bool) string {
	var base string
	if v2 {
		if host := str(s.root["host"]); host != "" {
			scheme := "https"
			schemes := array(cmp.Or(op["schemes"], s.root["schemes"]))
			if len(schemes) > 0 && slices.Contains([]string{"http", "https"}, str(schemes[0])) {
				scheme = str(schemes[0])
			}
			base = scheme + "://" + host
		}
		base += str(s.root["basePath"])
	} else {
		for _, scope := range []object{op, path, s.root} {
			if servers := array(scope["servers"]); len(servers) != 0 {
				server := asObject(servers[0])
				base = str(server["url"])
				for name, variable := range asObject(server["variables"]) {
					base = strings.ReplaceAll(base, "{"+name+"}", str(asObject(variable)["default"]))
				}
				break
			}
		}
	}
	if u, err := url.Parse(base); err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
		return strings.TrimRight(base, "/")
	}
	baseKey := "openapi_base_" + s.collection.ID
	if !s.variables[baseKey] {
		s.warnings = append(s.warnings, "文档使用相对或未指定的服务地址，请填写并启用集合变量 "+baseKey)
	}
	baseVar := s.variable(baseKey, "", false)
	if strings.HasPrefix(base, "/") && !strings.HasPrefix(base, "//") {
		return baseVar + strings.TrimRight(base, "/")
	}
	return baseVar
}

func (s *specification) importOperation(path, method string, entry, operation object, v2 bool) {
	method = strings.ToUpper(method)
	name := cmp.Or(str(operation["summary"]), str(operation["operationId"]), method+" "+path)
	r := newRequest(name, method, s.base(entry, operation, v2)+path)
	r.Description = str(operation["description"])
	parameters := make(map[string]object)
	var order []string
	for _, level := range []object{entry, operation} {
		for _, raw := range array(level["parameters"]) {
			p := s.resolve(raw)
			if p == nil {
				s.warnings = append(s.warnings, name+" 有无法解析的参数引用")
				continue
			}
			key := str(p["in"]) + ":" + str(p["name"])
			if _, exists := parameters[key]; !exists {
				order = append(order, key)
			}
			parameters[key] = p
		}
	}
	for _, key := range order {
		p := parameters[key]
		paramName := str(p["name"])
		example := cmp.Or(p["example"], p["default"], s.example(s.resolve(p["schema"]), 0))
		required, _ := p["required"].(bool)
		switch str(p["in"]) {
		case "path":
			value := url.PathEscape(parameterValue(example))
			r.URL = strings.ReplaceAll(r.URL, "{"+paramName+"}", s.variable("path_"+paramName, value, true))
		case "query", "header":
			values := array(example)
			if len(values) == 0 {
				if values != nil {
					values = []any{""}
				} else {
					values = []any{example}
				}
			}
			for _, value := range values {
				kv := row(paramName, parameterValue(value), required || example != nil)
				kv.Description = str(p["description"])
				if str(p["in"]) == "query" {
					r.Params = append(r.Params, kv)
				} else {
					r.Headers = append(r.Headers, kv)
				}
			}
		case "body":
			media := "application/json"
			if consumes := array(cmp.Or(operation["consumes"], s.root["consumes"])); len(consumes) > 0 && str(consumes[0]) != "" {
				media = str(consumes[0])
			}
			s.body(&r, media, example)
		case "formData":
			formType := "formdata"
			if consumes := array(cmp.Or(operation["consumes"], s.root["consumes"])); len(consumes) > 0 {
				if m, _, _ := mime.ParseMediaType(str(consumes[0])); m == "application/x-www-form-urlencoded" && str(p["type"]) != "file" {
					formType = "urlencoded"
				}
			}
			if r.Body.Type == "none" || formType == "formdata" {
				r.Body.Type = formType
			}
			field := row(paramName, parameterValue(example), required || example != nil)
			if str(p["type"]) == "file" {
				field.Kind = "file"
				field.Value = ""
			}
			if r.Body.Type == "urlencoded" {
				r.Body.URLEncoded = append(r.Body.URLEncoded, field)
			} else {
				r.Body.FormData = append(r.Body.FormData, field)
			}
		}
	}
	if raw := operation["requestBody"]; raw != nil {
		body := s.resolve(raw)
		content := asObject(body["content"])
		preferred := slices.Sorted(maps.Keys(content))
		if len(preferred) > 0 {
			media := preferred[0]
			if content["application/json"] != nil {
				media = "application/json"
			}
			detail := asObject(content[media])
			example := detail["example"]
			if examples := asObject(detail["examples"]); example == nil && len(examples) != 0 {
				example = s.resolve(examples[slices.Sorted(maps.Keys(examples))[0]])["value"]
			}
			s.body(&r, media, cmp.Or(example, s.example(s.resolve(detail["schema"]), 0)))
		} else {
			s.warnings = append(s.warnings, name+" 有无法导入的请求正文")
		}
	}
	s.importAuth(&r, operation, v2)
	addRequest(&s.collection, r)
}

func (s *specification) example(schema object, depth int) any {
	if depth >= 8 || schema == nil {
		return nil
	}
	if value := cmp.Or(schema["example"], schema["default"]); value != nil {
		return value
	}
	if enum := array(schema["enum"]); len(enum) > 0 {
		return enum[0]
	}
	if props := asObject(schema["properties"]); props != nil {
		sample := make(object)
		for _, name := range array(schema["required"]) {
			key := str(name)
			if part := s.example(s.resolve(props[key]), depth+1); part != nil {
				sample[key] = part
			}
		}
		return sample
	}
	return nil
}

func parameterValue(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	raw, _ := json.Marshal(value, json.Deterministic(true))
	return string(raw)
}

func (s *specification) body(r *model.Request, media string, example any) {
	parsedMedia, _, _ := mime.ParseMediaType(media)
	if parsedMedia == "" {
		parsedMedia = strings.TrimSpace(media)
	}
	switch parsedMedia {
	case "application/x-www-form-urlencoded", "multipart/form-data":
		r.Body.Type = "urlencoded"
		if parsedMedia == "multipart/form-data" {
			r.Body.Type = "formdata"
		}
		fields := asObject(example)
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := row(key, parameterValue(fields[key]), true)
			if r.Body.Type == "urlencoded" {
				r.Body.URLEncoded = append(r.Body.URLEncoded, field)
			} else {
				r.Body.FormData = append(r.Body.FormData, field)
			}
		}
	default:
		lang := language(media)
		text := parameterValue(example)
		if example != nil && lang == "json" {
			raw, _ := json.Marshal(example, json.Deterministic(true))
			text = string(raw)
		}
		r.Body = model.Body{Type: "raw", Lang: lang, Raw: text}
		r.Headers = append(r.Headers, row("Content-Type", media, true))
	}
}

func (s *specification) importAuth(r *model.Request, op object, v2 bool) {
	security, hasOverride := op["security"]
	if !hasOverride {
		security = s.root["security"]
	}
	alternatives := array(security)
	if len(alternatives) == 0 {
		return
	}
	definitions := asObject(asObject(s.root["components"])["securitySchemes"])
	if v2 {
		definitions = asObject(s.root["securityDefinitions"])
	}
	first := asObject(alternatives[0])
	if len(first) == 0 {
		return
	}
	if len(first) != 1 {
		s.warnings = append(s.warnings, r.Name+" 的组合鉴权需要手动配置")
		return
	}
	for key := range first {
		auth := s.resolve(definitions[key])
		switch {
		case str(auth["type"]) == "apiKey" && slices.Contains([]string{"header", "query"}, str(auth["in"])):
			r.Auth = model.Auth{Type: "apikey", In: str(auth["in"]), Key: str(auth["name"]), Value: s.variable(key, "", false)}
		case strings.EqualFold(str(auth["type"]), "basic") || strings.EqualFold(str(auth["scheme"]), "basic"):
			r.Auth = model.Auth{Type: "basic", Username: s.variable(key+"_username", "", false), Password: s.variable(key+"_password", "", false)}
		case strings.EqualFold(str(auth["scheme"]), "digest"):
			r.Auth = model.Auth{Type: "digest", Username: s.variable(key+"_username", "", false), Password: s.variable(key+"_password", "", false)}
		case strings.EqualFold(str(auth["scheme"]), "ntlm"):
			r.Auth = model.Auth{Type: "ntlm", Username: s.variable(key+"_username", "", false), Password: s.variable(key+"_password", "", false)}
		case strings.EqualFold(str(auth["scheme"]), "AWS4-HMAC-SHA256"):
			r.Auth = model.Auth{Type: "awsv4", Username: s.variable(key+"_accessKey", "", false),
				Password: s.variable(key+"_secretKey", "", false), Region: str(auth["x-postgo-region"]), Service: str(auth["x-postgo-service"])}
		case strings.EqualFold(str(auth["scheme"]), "bearer"):
			r.Auth = model.Auth{Type: "bearer", Token: s.variable(key, "", false)}
		default:
			s.warnings = append(s.warnings, r.Name+" 的鉴权类型需要手动配置")
		}
	}
}
