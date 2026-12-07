package importspec

import (
	"cmp"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"mime"
	"regexp"
	"slices"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
)

type insomniaField struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	FileName string `json:"fileName"`
	Type     string `json:"type"`
	Disabled bool   `json:"disabled"`
}

type insomniaResource struct {
	ID          string                    `json:"_id"`
	Kind        string                    `json:"_type"`
	ParentID    string                    `json:"parentId"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Method      string                    `json:"method"`
	URL         string                    `json:"url"`
	Headers     []insomniaField           `json:"headers"`
	Parameters  []insomniaField           `json:"parameters"`
	Data        map[string]jsontext.Value `json:"data"`
	Body        struct {
		MimeType string          `json:"mimeType"`
		Text     string          `json:"text"`
		FileName string          `json:"fileName"`
		Params   []insomniaField `json:"params"`
	} `json:"body"`
	Authentication struct {
		Kind                                                 string `json:"type"`
		Username, Password, Token, Prefix, Key, Value, AddTo string
		AccessKeyID                                          string `json:"accessKeyId"`
		SecretAccessKey                                      string `json:"secretAccessKey"`
		SessionToken                                         string `json:"sessionToken"`
		Region                                               string `json:"region"`
		Service                                              string `json:"service"`
		Disabled                                             bool
	} `json:"authentication"`
}

var insomniaTemplate = regexp.MustCompile(`\{\{\s*(?:_\.)?([a-zA-Z_][a-zA-Z0-9_.-]*)\s*\}\}`)

func convertInsomniaTemplate(text string) string {
	return insomniaTemplate.ReplaceAllString(text, "{{$1}}")
}

// Insomnia imports the JSON v4 resource export, retaining resource order and nesting.
func Insomnia(data []byte) ([]model.Collection, []model.Environment, []string, error) {
	var document struct {
		Resources []insomniaResource `json:"resources"`
	}
	if err := json.Unmarshal(data, &document, json.MatchCaseInsensitiveNames(true)); err != nil {
		return nil, nil, nil, fmt.Errorf("Insomnia JSON 无效：%w", err)
	}
	if len(document.Resources) == 0 {
		return nil, nil, nil, errors.New("请选择包含资源的 Insomnia v4 JSON 导出文件")
	}
	var warnings []string
	children := make(map[string][]insomniaResource)
	seen := make(map[string]bool)
	for _, resource := range document.Resources {
		if resource.ID == "" {
			continue
		}
		if seen[resource.ID] {
			warnings = append(warnings, "已跳过重复的 Insomnia 资源 ID")
			continue
		}
		seen[resource.ID] = true
		children[resource.ParentID] = append(children[resource.ParentID], resource)
		if resource.Kind == "websocket_request" || resource.Kind == "grpc_request" {
			warnings = append(warnings, resource.Name+" 需要原协议客户端，已跳过")
		}
	}
	clear(seen)
	var collections []model.Collection
	var environments []model.Environment
	var visitItem func(insomniaResource, int) (model.Item, bool)
	visitItem = func(resource insomniaResource, depth int) (model.Item, bool) {
		if seen[resource.ID] || depth > 128 || resource.ID == "" {
			return model.Item{}, false
		}
		seen[resource.ID] = true
		switch resource.Kind {
		case "request_group":
			item := model.Item{ID: idgen.New("fld_"), Name: resource.Name, Kind: "folder", Description: resource.Description}
			if auth := insomniaAuth(resource, &warnings); auth.Type != "inherit" {
				item.Auth = &auth
			}
			for _, child := range children[resource.ID] {
				if next, ok := visitItem(child, depth+1); ok {
					item.Items = append(item.Items, next)
				}
			}
			return item, true
		case "request":
			request := insomniaRequest(resource, &warnings)
			return model.Item{ID: idgen.New("itm_"), Kind: "request", Name: request.Name, Request: &request}, true
		default:
			return model.Item{}, false
		}
	}
	var visitEnvironment func(insomniaResource, map[string]jsontext.Value, int)
	visitEnvironment = func(resource insomniaResource, inherited map[string]jsontext.Value, depth int) {
		if seen[resource.ID] || depth > 128 {
			return
		}
		seen[resource.ID] = true
		all := mergeInsomniaData(inherited, resource.Data, 0)
		environments = append(environments, model.Environment{
			ID: idgen.New("env_"), Name: cmp.Or(resource.Name, "Insomnia 环境"), Variables: insomniaVariables(all, ""),
		})
		for _, child := range children[resource.ID] {
			if child.Kind == "environment" {
				visitEnvironment(child, all, depth+1)
			}
		}
	}
	for _, resource := range document.Resources {
		if resource.Kind != "workspace" || resource.ID == "" || seen[resource.ID] {
			continue
		}
		seen[resource.ID] = true
		collection := newCollection(cmp.Or(resource.Name, "Insomnia 集合"))
		collection.Description = resource.Description
		for _, child := range children[resource.ID] {
			if child.Kind == "environment" {
				collection.Variables = append(collection.Variables, insomniaVariables(child.Data, "")...)
				visitEnvironment(child, nil, 0)
			} else if next, ok := visitItem(child, 0); ok {
				collection.Items = append(collection.Items, next)
			}
		}
		collections = append(collections, collection)
	}
	orphaned := newCollection("Insomnia 请求")
	for _, resource := range document.Resources {
		if seen[resource.ID] || resource.ID == "" {
			continue
		}
		if resource.Kind == "environment" {
			visitEnvironment(resource, nil, 0)
		} else if item, ok := visitItem(resource, 0); ok {
			orphaned.Items = append(orphaned.Items, item)
		}
	}
	if len(orphaned.Items) != 0 {
		collections = append(collections, orphaned)
	}
	if len(collections)+len(environments) == 0 {
		return nil, nil, warnings, errors.New("Insomnia 文档中没有可导入的资源")
	}
	return collections, environments, warnings, nil
}

func mergeInsomniaData(base, override map[string]jsontext.Value, depth int) map[string]jsontext.Value {
	all := make(map[string]jsontext.Value, len(base)+len(override))
	maps.Copy(all, base)
	for k, v := range override {
		if prev, exists := all[k]; exists && depth < 16 && prev.Kind() == '{' && v.Kind() == '{' {
			var prevMap, nextMap map[string]jsontext.Value
			if json.Unmarshal(prev, &prevMap) == nil && json.Unmarshal(v, &nextMap) == nil {
				merged := mergeInsomniaData(prevMap, nextMap, depth+1)
				if raw, err := json.Marshal(merged, json.Deterministic(true)); err == nil {
					all[k] = raw
					continue
				}
			}
		}
		all[k] = v
	}
	return all
}

func insomniaVariables(data map[string]jsontext.Value, parent string) []model.KV {
	var out []model.KV
	for _, name := range slices.Sorted(maps.Keys(data)) {
		value := data[name]
		var text string
		if value.Kind() == '"' {
			_ = json.Unmarshal(value, &text)
		} else {
			text = string(value)
		}
		out = append(out, row(parent+name, convertInsomniaTemplate(text), true))
		if value.Kind() == '{' && len(parent) < 256 {
			var nested map[string]jsontext.Value
			if json.Unmarshal(value, &nested) == nil {
				out = append(out, insomniaVariables(nested, parent+name+".")...)
			}
		}
	}
	return out
}

func insomniaAuth(resource insomniaResource, warnings *[]string) model.Auth {
	auth := resource.Authentication
	if auth.Disabled {
		return model.Auth{Type: "none"}
	}
	t := convertInsomniaTemplate
	switch strings.ToLower(auth.Kind) {
	case "", "inherit":
		return model.Auth{Type: "inherit"}
	case "none", "noauth":
		return model.Auth{Type: "none"}
	case "basic":
		return model.Auth{Type: "basic", Username: t(auth.Username), Password: t(auth.Password)}
	case "digest":
		return model.Auth{Type: "digest", Username: t(auth.Username), Password: t(auth.Password)}
	case "ntlm":
		return model.Auth{Type: "ntlm", Username: t(auth.Username), Password: t(auth.Password)}
	case "iam", "awsv4":
		return model.Auth{Type: "awsv4", Username: t(auth.AccessKeyID), Password: t(auth.SecretAccessKey),
			Token: t(auth.SessionToken), Region: t(auth.Region), Service: t(auth.Service)}
	case "apikey":
		where := "header"
		if strings.EqualFold(auth.AddTo, "query") || strings.EqualFold(auth.AddTo, "queryParams") {
			where = "query"
		}
		return model.Auth{Type: "apikey", In: where, Key: t(auth.Key), Value: t(auth.Value)}
	case "bearer":
		if auth.Prefix == "" || strings.EqualFold(auth.Prefix, "Bearer") {
			return model.Auth{Type: "bearer", Token: t(auth.Token)}
		}
		return model.Auth{Type: "apikey", In: "header", Key: "Authorization", Value: t(auth.Prefix + " " + auth.Token)}
	default:
		*warnings = append(*warnings, resource.Name+" 的 Insomnia 认证需要手动配置")
		return model.Auth{Type: "none"}
	}
}

func insomniaRequest(resource insomniaResource, warnings *[]string) model.Request {
	t := convertInsomniaTemplate
	r := newRequest(resource.Name, strings.ToUpper(cmp.Or(resource.Method, "GET")), t(resource.URL))
	r.ID, r.Description = idgen.New("req_"), resource.Description
	r.Auth = insomniaAuth(resource, warnings)
	if len(resource.Parameters) != 0 {
		r.Params = nil
		for _, p := range resource.Parameters {
			r.Params = append(r.Params, row(t(p.Name), t(p.Value), !p.Disabled))
		}
	}
	hasContentType := false
	for _, header := range resource.Headers {
		r.Headers = append(r.Headers, row(t(header.Name), t(header.Value), !header.Disabled))
		hasContentType = hasContentType || (!header.Disabled && strings.EqualFold(header.Name, "Content-Type"))
	}
	body := resource.Body
	media, _, _ := mime.ParseMediaType(body.MimeType)
	if media == "" {
		media = strings.TrimSpace(body.MimeType)
	}
	switch media {
	case "application/x-www-form-urlencoded", "multipart/form-data":
		r.Body.Type = "urlencoded"
		fields := &r.Body.URLEncoded
		if media == "multipart/form-data" {
			r.Body.Type, fields = "formdata", &r.Body.FormData
		}
		for _, p := range body.Params {
			field := row(t(p.Name), t(p.Value), !p.Disabled)
			if r.Body.Type == "formdata" && (p.Type == "file" || p.FileName != "") {
				field.Kind, field.Value = "file", t(p.FileName)
			}
			*fields = append(*fields, field)
		}
	case "application/graphql":
		var gql struct {
			Query     string         `json:"query"`
			Variables jsontext.Value `json:"variables"`
		}
		if json.Unmarshal([]byte(body.Text), &gql) == nil {
			r.Body = model.Body{
				Type:    "graphql",
				GraphQL: model.GraphQLBody{Query: t(gql.Query), Variables: t(string(gql.Variables))},
			}
		} else {
			r.Body = model.Body{Type: "raw", Lang: "json", Raw: t(body.Text)}
		}
	default:
		if body.FileName != "" {
			r.Body = model.Body{Type: "binary", File: t(body.FileName)}
		} else if body.Text != "" || body.MimeType != "" {
			r.Body = model.Body{Type: "raw", Lang: language(body.MimeType), Raw: t(body.Text)}
		}
	}
	if !hasContentType && body.MimeType != "" && r.Body.Type != "formdata" {
		r.Headers = append(r.Headers, row("Content-Type", body.MimeType, true))
	}
	return r
}
