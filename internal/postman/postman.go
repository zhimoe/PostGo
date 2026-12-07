// Package postman imports and exports Postman Collection v2.1 and
// Environment JSON.
package postman

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/query"
)

type collection struct {
	Info     info   `json:"info"`
	Item     []item `json:"item"`
	Variable []kv   `json:"variable,omitempty"`
	Auth     *auth  `json:"auth,omitempty"`
}

type info struct {
	PostmanID   string `json:"_postman_id,omitempty"`
	Name        string `json:"name"`
	Description any    `json:"description,omitempty"`
	Schema      string `json:"schema,omitempty"`
}

type item struct {
	Auth        *auth           `json:"auth,omitempty"`
	Name        string          `json:"name"`
	Description any             `json:"description,omitempty"`
	Item        *[]item         `json:"item,omitempty"`
	Request     json.RawMessage `json:"request,omitempty"`
}

type request struct {
	Method      string `json:"method,omitempty"`
	Header      []kv   `json:"header,omitempty"`
	Body        *body  `json:"body,omitempty"`
	URL         urlT   `json:"url,omitempty"`
	Auth        *auth  `json:"auth,omitempty"`
	Description any    `json:"description,omitempty"`
}

type stringList []string

func (s *stringList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, `"`) {
		var single string
		if err := json.Unmarshal(data, &single); err != nil {
			return err
		}
		if single != "" {
			*s = []string{single}
		}
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*s = list
	return nil
}

type urlT struct {
	Raw      string     `json:"raw,omitempty"`
	Protocol string     `json:"protocol,omitempty"`
	Host     stringList `json:"host,omitempty"`
	Port     string     `json:"port,omitempty"`
	Path     stringList `json:"path,omitempty"`
	Query    []kv       `json:"query,omitempty"`
}

// UnmarshalJSON accepts a plain URL string as well as Postman's object.
func (u *urlT) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, `"`) {
		return json.Unmarshal(data, &u.Raw)
	}
	type plain urlT
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*u = urlT(p)
	return nil
}

type kv struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	Type        string `json:"type,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	Enabled     *bool  `json:"enabled,omitempty"`
	Description any    `json:"description,omitempty"`
	Src         any    `json:"src,omitempty"`
}

type body struct {
	Mode       string   `json:"mode"`
	Raw        string   `json:"raw,omitempty"`
	Options    *options `json:"options,omitempty"`
	URLEncoded []kv     `json:"urlencoded,omitempty"`
	FormData   []kv     `json:"formdata,omitempty"`
	File       *fileRef `json:"file,omitempty"`
	GraphQL    *graphql `json:"graphql,omitempty"`
}

type options struct {
	Raw struct {
		Language string `json:"language"`
	} `json:"raw"`
}

type fileRef struct {
	Src string `json:"src,omitempty"`
}

type graphql struct {
	Query     string `json:"query"`
	Variables string `json:"variables,omitempty"`
}

type auth struct {
	Type   string `json:"type"`
	Basic  []kv   `json:"basic,omitempty"`
	Digest []kv   `json:"digest,omitempty"`
	NTLM   []kv   `json:"ntlm,omitempty"`
	AWSV4  []kv   `json:"awsv4,omitempty"`
	Bearer []kv   `json:"bearer,omitempty"`
	APIKey []kv   `json:"apikey,omitempty"`
}

type environment struct {
	ID     string     `json:"id,omitempty"`
	Name   string     `json:"name"`
	Values []envValue `json:"values"`
	Scope  string     `json:"_postman_variable_scope,omitempty"`
}

type envValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type dump struct {
	Collections  []collection  `json:"collections"`
	Environments []environment `json:"environments"`
}

// Import reads a Postman collection, environment, or data dump.
func Import(data []byte) ([]model.Collection, []model.Environment, []string, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, nil, nil, fmt.Errorf("不是有效的 Postman JSON：%w", err)
	}
	var warnings []string
	switch {
	case probe["collections"] != nil || probe["environments"] != nil:
		var d dump
		if err := json.Unmarshal(data, &d); err != nil {
			return nil, nil, nil, err
		}
		var collections []model.Collection
		for _, c := range d.Collections {
			out, w := convertCollection(c)
			collections = append(collections, out)
			warnings = append(warnings, w...)
		}
		var environments []model.Environment
		for _, e := range d.Environments {
			environments = append(environments, convertEnvironment(e))
		}
		if len(collections) == 0 && len(environments) == 0 {
			return nil, nil, warnings, errors.New("Postman 文档中没有可导入的集合或环境")
		}
		return collections, environments, warnings, nil
	case probe["info"] != nil || probe["item"] != nil:
		var c collection
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, nil, nil, err
		}
		out, w := convertCollection(c)
		return []model.Collection{out}, nil, w, nil
	case probe["values"] != nil || probe["_postman_variable_scope"] != nil:
		var e environment
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, nil, nil, err
		}
		return nil, []model.Environment{convertEnvironment(e)}, nil, nil
	}
	return nil, nil, nil, errors.New("无法识别的 Postman 文件：既不是集合，也不是环境")
}

func convertCollection(c collection) (model.Collection, []string) {
	out := model.Collection{
		ID:          idgen.New("col_"),
		Name:        strings.TrimSpace(c.Info.Name),
		Description: text(c.Info.Description),
		Variables:   convertVariables(c.Variable),
		Items:       []model.Item{},
	}
	if out.Name == "" {
		out.Name = "导入的集合"
	}
	var warnings []string
	if c.Auth != nil {
		out.Auth = new(convertAuth(c.Auth, &warnings))
	}
	for _, it := range c.Item {
		out.Items = append(out.Items, convertItem(it, &warnings)...)
	}
	return out, warnings
}

func convertItem(it item, warnings *[]string) []model.Item {
	if it.Item != nil {
		folder := model.Item{
			ID:          idgen.New("fld_"),
			Kind:        "folder",
			Name:        strings.TrimSpace(it.Name),
			Description: text(it.Description),
			Items:       []model.Item{},
		}
		if folder.Name == "" {
			folder.Name = "文件夹"
		}
		if it.Auth != nil {
			folder.Auth = new(convertAuth(it.Auth, warnings))
		}
		for _, child := range *it.Item {
			folder.Items = append(folder.Items, convertItem(child, warnings)...)
		}
		return []model.Item{folder}
	}
	req, ok := convertRequest(it, warnings)
	if !ok {
		return nil
	}
	return []model.Item{{
		ID:          idgen.New("itm_"),
		Kind:        "request",
		Name:        req.Name,
		Request:     &req,
		Description: req.Description,
	}}
}

func convertRequest(it item, warnings *[]string) (model.Request, bool) {
	req := model.Request{
		ID:      idgen.New("req_"),
		Name:    strings.TrimSpace(it.Name),
		Method:  "GET",
		Params:  []model.KV{},
		Headers: []model.KV{},
		Body:    model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}},
		Auth:    model.Auth{Type: "none"},
	}
	var pr request
	raw := strings.TrimSpace(string(it.Request))
	if raw == "" || raw == "null" {
		return req, false
	}
	stringRequest := strings.HasPrefix(raw, `"`)
	if stringRequest {
		var onlyURL string
		if err := json.Unmarshal(it.Request, &onlyURL); err == nil {
			req.URL = onlyURL
		}
	} else if err := json.Unmarshal(it.Request, &pr); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("请求 %q 无法解析：%v", it.Name, err))
		return req, false
	}
	if pr.Method != "" {
		req.Method = strings.ToUpper(pr.Method)
	}
	if !stringRequest {
		req.URL = pr.URL.Raw
		if req.URL == "" {
			req.URL = buildURL(pr.URL)
		}
	}
	if req.Name == "" {
		req.Name = req.Method + " " + req.URL
	}
	req.Description = text(pr.Description)
	if req.Description == "" {
		req.Description = text(it.Description)
	}
	for _, h := range pr.Header {
		if h.Key == "" {
			continue
		}
		req.Headers = append(req.Headers, model.KV{
			ID: idgen.New("h_"), Key: h.Key, Value: h.Value,
			Description: text(h.Description), Enabled: !h.Disabled,
		})
	}
	for _, q := range pr.URL.Query {
		if q.Key == "" {
			continue
		}
		req.Params = append(req.Params, model.KV{
			ID: idgen.New("p_"), Key: q.Key, Value: q.Value,
			Description: text(q.Description), Enabled: !q.Disabled,
		})
	}
	if len(req.Params) == 0 {
		req.Params = query.Parse(req.URL)
	}
	if pr.Body != nil {
		req.Body = convertBody(*pr.Body, warnings)
	}
	req.Auth = convertAuth(pr.Auth, warnings)
	if pr.Auth == nil {
		req.Auth.Type = "inherit"
	}
	return req, true
}

func convertBody(b body, warnings *[]string) model.Body {
	out := model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}}
	switch b.Mode {
	case "raw":
		out.Type = "raw"
		out.Raw = b.Raw
		if b.Options != nil && b.Options.Raw.Language != "" {
			out.Lang = b.Options.Raw.Language
		} else {
			out.Lang = "text"
		}
	case "urlencoded":
		out.Type = "urlencoded"
		for _, kv := range b.URLEncoded {
			out.URLEncoded = append(out.URLEncoded, model.KV{
				ID: idgen.New("f_"), Key: kv.Key, Value: kv.Value,
				Description: text(kv.Description), Enabled: !kv.Disabled,
			})
		}
	case "formdata":
		out.Type = "formdata"
		for _, kv := range b.FormData {
			entry := model.KV{
				ID: idgen.New("f_"), Key: kv.Key, Value: kv.Value,
				Description: text(kv.Description), Enabled: !kv.Disabled, Kind: "text",
			}
			if kv.Type == "file" {
				entry.Kind = "file"
				entry.Value = srcPath(kv.Src)
			}
			out.FormData = append(out.FormData, entry)
		}
	case "file":
		out.Type = "binary"
		if b.File != nil {
			out.File = b.File.Src
		}
	case "graphql":
		out.Type = "graphql"
		if b.GraphQL != nil {
			out.GraphQL = model.GraphQLBody{Query: b.GraphQL.Query, Variables: b.GraphQL.Variables}
		}
	case "":
		// no body
	default:
		*warnings = append(*warnings, fmt.Sprintf("未知的 Body 模式 %q，已按 none 导入", b.Mode))
	}
	return out
}

func convertAuth(a *auth, warnings *[]string) model.Auth {
	out := model.Auth{Type: "none"}
	if a == nil {
		return out
	}
	get := func(rows []kv, key string) string {
		for _, row := range rows {
			if strings.EqualFold(row.Key, key) {
				return row.Value
			}
		}
		return ""
	}
	switch a.Type {
	case "basic":
		out.Type = "basic"
		out.Username = get(a.Basic, "username")
		out.Password = get(a.Basic, "password")
	case "digest":
		out.Type = "digest"
		out.Username = get(a.Digest, "username")
		out.Password = get(a.Digest, "password")
	case "ntlm":
		out.Type = "ntlm"
		out.Username = get(a.NTLM, "username")
		out.Password = get(a.NTLM, "password")
		if domain := get(a.NTLM, "domain"); domain != "" && !strings.Contains(out.Username, "\\") {
			out.Username = domain + "\\" + out.Username
		}
	case "awsv4":
		out.Type = "awsv4"
		out.Username = get(a.AWSV4, "accessKey")
		out.Password = get(a.AWSV4, "secretKey")
		out.Token = get(a.AWSV4, "sessionToken")
		out.Region = get(a.AWSV4, "region")
		out.Service = get(a.AWSV4, "service")
	case "bearer":
		out.Type = "bearer"
		out.Token = get(a.Bearer, "token")
	case "apikey":
		out.Type = "apikey"
		out.Key = get(a.APIKey, "key")
		out.Value = get(a.APIKey, "value")
		out.In = get(a.APIKey, "in")
		if out.In == "" {
			out.In = "header"
		}
	case "", "noauth":
	case "inherit":
		out.Type = "inherit"
	default:
		*warnings = append(*warnings, fmt.Sprintf("Auth 类型 %q 暂不支持，已按无认证导入", a.Type))
	}
	return out
}

func convertEnvironment(e environment) model.Environment {
	out := model.Environment{ID: idgen.New("env_"), Name: strings.TrimSpace(e.Name), Variables: []model.KV{}}
	if out.Name == "" {
		out.Name = "导入的环境"
	}
	for _, v := range e.Values {
		enabled := !(v.Enabled != nil && !*v.Enabled)
		out.Variables = append(out.Variables, model.KV{
			ID: idgen.New("v_"), Key: v.Key, Value: v.Value, Enabled: enabled, Secret: strings.EqualFold(v.Type, "secret"),
		})
	}
	return out
}

func convertVariables(vars []kv) []model.KV {
	out := []model.KV{}
	for _, v := range vars {
		if v.Key == "" {
			continue
		}
		enabled := !v.Disabled
		if v.Enabled != nil {
			enabled = *v.Enabled && !v.Disabled
		}
		out = append(out, model.KV{ID: idgen.New("v_"), Key: v.Key, Value: v.Value, Enabled: enabled, Secret: strings.EqualFold(v.Type, "secret")})
	}
	return out
}

func buildURL(u urlT) string {
	var b strings.Builder
	if u.Protocol != "" {
		b.WriteString(u.Protocol)
		b.WriteString("://")
	}
	if len(u.Host) > 0 {
		b.WriteString(strings.Join(u.Host, "."))
	}
	if u.Port != "" {
		b.WriteString(":")
		b.WriteString(u.Port)
	}
	if len(u.Path) > 0 {
		b.WriteString("/")
		b.WriteString(strings.Join(u.Path, "/"))
	}
	rows := make([]model.KV, 0, len(u.Query))
	for _, row := range u.Query {
		rows = append(rows, model.KV{Key: row.Key, Value: row.Value, Enabled: !row.Disabled})
	}
	return query.Build(b.String(), rows, nil)
}

func srcPath(src any) string {
	switch v := src.(type) {
	case string:
		return v
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				return s
			}
		}
	}
	return ""
}

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		if content, ok := t["content"].(string); ok {
			return content
		}
	}
	return ""
}

// ExportCollection writes a Postman Collection v2.1 document.
func ExportCollection(c model.Collection) ([]byte, error) {
	if err := validateExport(c.Items); err != nil {
		return nil, err
	}
	out := collection{
		Info: info{
			PostmanID:   idgen.New(""),
			Name:        c.Name,
			Description: c.Description,
			Schema:      "https://schema.getpostman.com/json/collection/v2.1.0/collection.json",
		},
		Item:     exportItems(c.Items),
		Auth:     exportOptionalAuth(c.Auth),
		Variable: exportVariables(c.Variables),
	}
	return json.MarshalIndent(out, "", "  ")
}

func validateExport(items []model.Item) error {
	for _, item := range items {
		if item.Request != nil {
			body := item.Request.Body
			if body.Type == "curl-data" || body.Type == "binary" && body.FileMode == "template" {
				return fmt.Errorf("请求 %q 使用 Postman v2.1 无法表示的文件数据转换", item.Name)
			}
			if body.Type == "formdata" {
				for _, row := range body.FormData {
					if row.Kind == "file-text" {
						return fmt.Errorf("请求 %q 的文本文件字段无法导出为 Postman v2.1", item.Name)
					}
				}
			}
		}
		if err := validateExport(item.Items); err != nil {
			return err
		}
	}
	return nil
}

func exportItems(items []model.Item) []item {
	out := []item{}
	for _, it := range items {
		if it.Kind == "folder" {
			out = append(out, item{
				Name:        it.Name,
				Description: it.Description,
				Item:        new(exportItems(it.Items)),
				Auth:        exportOptionalAuth(it.Auth),
			})
			continue
		}
		if it.Request == nil {
			continue
		}
		req := it.Request
		rawURL := query.Build(req.URL, req.Params, nil)
		out = append(out, item{
			Name:        it.Name,
			Description: req.Description,
			Request: mustJSON(request{
				Method: req.Method,
				Header: exportHeaders(req.Headers),
				Body:   exportBody(req.Body),
				URL: urlT{
					Raw:   rawURL,
					Query: exportQuery(req.Params),
				},
				Auth:        exportAuth(req.Auth),
				Description: req.Description,
			}),
		})
	}
	return out
}

func exportHeaders(rows []model.KV) []kv {
	out := []kv{}
	for _, h := range rows {
		out = append(out, kv{
			Key: h.Key, Value: h.Value, Type: "text",
			Disabled: !h.Enabled, Description: h.Description,
		})
	}
	return out
}

func exportQuery(rows []model.KV) []kv {
	out := []kv{}
	for _, q := range rows {
		out = append(out, kv{
			Key: q.Key, Value: q.Value, Disabled: !q.Enabled, Description: q.Description,
		})
	}
	return out
}

func exportVariables(rows []model.KV) []kv {
	out := []kv{}
	for _, v := range rows {
		kind := "string"
		if v.Secret {
			kind = "secret"
		}
		out = append(out, kv{Key: v.Key, Value: v.Value, Disabled: !v.Enabled, Type: kind})
	}
	return out
}

func exportBody(b model.Body) *body {
	switch b.Type {
	case "raw":
		opts := &options{}
		opts.Raw.Language = b.Lang
		return &body{Mode: "raw", Raw: b.Raw, Options: opts}
	case "urlencoded":
		rows := []kv{}
		for _, row := range b.URLEncoded {
			rows = append(rows, kv{Key: row.Key, Value: row.Value, Disabled: !row.Enabled, Description: row.Description})
		}
		return &body{Mode: "urlencoded", URLEncoded: rows}
	case "formdata":
		rows := []kv{}
		for _, row := range b.FormData {
			entry := kv{Key: row.Key, Value: row.Value, Disabled: !row.Enabled, Description: row.Description, Type: "text"}
			if row.Kind == "file" {
				entry.Type = "file"
				entry.Value = ""
				entry.Src = row.Value
			}
			rows = append(rows, entry)
		}
		return &body{Mode: "formdata", FormData: rows}
	case "binary":
		return &body{Mode: "file", File: &fileRef{Src: b.File}}
	case "graphql":
		return &body{Mode: "graphql", GraphQL: &graphql{Query: b.GraphQL.Query, Variables: b.GraphQL.Variables}}
	}
	return nil
}

func exportOptionalAuth(a *model.Auth) *auth {
	if a == nil {
		return nil
	}
	return exportAuth(*a)
}

func exportAuth(a model.Auth) *auth {
	if a.Type == "inherit" {
		return nil
	}
	switch a.Type {
	case "basic":
		return &auth{Type: "basic", Basic: []kv{
			{Key: "username", Value: a.Username, Type: "string"},
			{Key: "password", Value: a.Password, Type: "string"},
		}}
	case "digest":
		return &auth{Type: "digest", Digest: []kv{
			{Key: "username", Value: a.Username, Type: "string"},
			{Key: "password", Value: a.Password, Type: "string"},
		}}
	case "ntlm":
		domain, user, ok := strings.Cut(a.Username, "\\")
		if !ok {
			domain, user = "", a.Username
		}
		return &auth{Type: "ntlm", NTLM: []kv{
			{Key: "username", Value: user, Type: "string"},
			{Key: "password", Value: a.Password, Type: "string"},
			{Key: "domain", Value: domain, Type: "string"},
		}}
	case "awsv4":
		return &auth{Type: "awsv4", AWSV4: []kv{
			{Key: "accessKey", Value: a.Username, Type: "string"},
			{Key: "secretKey", Value: a.Password, Type: "string"},
			{Key: "sessionToken", Value: a.Token, Type: "string"},
			{Key: "region", Value: a.Region, Type: "string"},
			{Key: "service", Value: a.Service, Type: "string"},
		}}
	case "bearer":
		return &auth{Type: "bearer", Bearer: []kv{{Key: "token", Value: a.Token, Type: "string"}}}
	case "apikey":
		in := a.In
		if in == "" {
			in = "header"
		}
		return &auth{Type: "apikey", APIKey: []kv{
			{Key: "key", Value: a.Key, Type: "string"},
			{Key: "value", Value: a.Value, Type: "string"},
			{Key: "in", Value: in, Type: "string"},
		}}
	}
	return &auth{Type: "noauth"}
}

func mustJSON(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

// ExportEnvironment writes a Postman Environment document.
func ExportEnvironment(e model.Environment) ([]byte, error) {
	out := environment{
		ID:    idgen.New(""),
		Name:  e.Name,
		Scope: "environment",
		Values: func() []envValue {
			rows := []envValue{}
			for _, v := range e.Variables {
				enabled := v.Enabled
				kind := "default"
				if v.Secret {
					kind = "secret"
				}
				rows = append(rows, envValue{Key: v.Key, Value: v.Value, Type: kind, Enabled: &enabled})
			}
			return rows
		}(),
	}
	return json.MarshalIndent(out, "", "  ")
}
