package workspace

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"postgo/internal/httpfile"
	"postgo/internal/idgen"
	"postgo/internal/importspec"
	"postgo/internal/model"
	"postgo/internal/postman"
	"postgo/internal/store"
)

// ImportPostmanText imports a collection, environment or Postman data dump
// from JSON text.
func (a *Service) ImportPostmanText(text string) (model.ImportResult, error) {
	collections, environments, warnings, err := postman.Import([]byte(text))
	if err != nil {
		return model.ImportResult{}, err
	}
	return a.storeImport(collections, environments, warnings)
}

func (a *Service) ImportSpecification(format, text string) (model.ImportResult, error) {
	if format == "insomnia" {
		collections, environments, warnings, err := importspec.Insomnia([]byte(text))
		if err != nil {
			return model.ImportResult{}, err
		}
		return a.storeImport(collections, environments, warnings)
	}
	var parse func([]byte) (model.Collection, []string, error)
	switch format {
	case "openapi":
		parse = importspec.OpenAPI
	case "har":
		parse = importspec.HAR
	default:
		return model.ImportResult{}, errors.New("不支持的导入格式")
	}
	collection, warnings, err := parse([]byte(text))
	if err != nil {
		return model.ImportResult{}, err
	}
	return a.storeImport([]model.Collection{collection}, nil, warnings)
}

func (a *Service) ExportCollectionOpenAPI(collectionID string) (importspec.OpenAPIExport, error) {
	collection, found := a.store.Collection(collectionID)
	if !found {
		return importspec.OpenAPIExport{}, errors.New("集合不存在")
	}
	return importspec.ExportOpenAPI(collection)
}

func (a *Service) storeImport(collections []model.Collection, environments []model.Environment, warnings []string) (model.ImportResult, error) {
	result := model.ImportResult{
		Collections:  []model.Collection{},
		Environments: []model.Environment{},
		Warnings:     warnings,
	}
	err := a.store.Update(func(w *model.Workspace) error {
		for _, col := range collections {
			if col.Name == "" {
				col.Name = "导入的集合"
			}
			w.Collections = append(w.Collections, col)
			result.Collections = append(result.Collections, model.CloneCollection(col))
		}
		for _, env := range environments {
			w.Environments = append(w.Environments, env)
			result.Environments = append(result.Environments, model.CloneEnvironment(env))
			if w.ActiveEnvironment == "" {
				w.ActiveEnvironment = env.ID
			}
		}
		return nil
	})
	return result, err
}

// ExportCollectionPostman writes a Postman Collection v2.1 document.
func (a *Service) ExportCollectionPostman(collectionID string) (string, error) {
	col, found := a.store.Collection(collectionID)
	if !found {
		return "", errors.New("集合不存在")
	}
	data, err := postman.ExportCollection(col)
	return string(data), err
}

// ExportEnvironmentPostman writes a Postman Environment document.
func (a *Service) ExportEnvironmentPostman(environmentID string) (string, error) {
	for _, env := range a.store.EnvironmentData().Environments {
		if env.ID == environmentID {
			data, err := postman.ExportEnvironment(env)
			return string(data), err
		}
	}
	return "", errors.New("环境不存在")
}

// ExportCollectionHTTP writes a collection as .http text.
func (a *Service) ExportCollectionHTTP(collectionID string) (string, error) {
	col, found := a.store.Collection(collectionID)
	if !found {
		return "", errors.New("集合不存在")
	}
	if err := validateHTTPExport(col.Items, model.ItemAuthSnapshot(col)); err != nil {
		return "", err
	}
	return httpfile.Generate(col), nil
}

// ExportItemHTTP writes one request or folder as an .http document.
func (a *Service) ExportItemHTTP(collectionID, itemID string) (string, error) {
	col, found := a.store.Collection(collectionID)
	if !found {
		return "", errors.New("集合不存在")
	}
	item := store.FindItem(col.Items, itemID)
	if item == nil {
		return "", errors.New("项目不存在")
	}
	partial := model.Collection{Name: col.Name, Variables: col.Variables, Items: []model.Item{model.CloneItem(*item)}}
	if err := validateHTTPExport(partial.Items, model.ItemAuthSnapshot(col)); err != nil {
		return "", err
	}
	resolveExportAuth(&col, partial.Items)
	return httpfile.Generate(partial), nil
}

func validateHTTPExport(items []model.Item, inherited map[string]model.Auth) error {
	for _, item := range items {
		if item.Request != nil {
			auth := item.Request.Auth
			if auth.Type == "inherit" {
				auth = inherited[item.ID]
			}
			if auth.Type == "digest" {
				return fmt.Errorf("请求 %q 需要 Digest 挑战认证，请导出为 cURL 或 Postman", item.Name)
			}
			if auth.Type == "awsv4" {
				return fmt.Errorf("请求 %q 需要 AWS SigV4，请导出为 cURL 或 Postman", item.Name)
			}
			if auth.Type == "ntlm" {
				return fmt.Errorf("请求 %q 需要 NTLM，请导出为 cURL 或 Postman", item.Name)
			}
			body := item.Request.Body
			if body.Type == "curl-data" {
				return fmt.Errorf("请求 %q 的 cURL 文件数据转换无法导出为 .http", item.Name)
			}
			if body.Type == "graphql" {
				if _, err := model.GraphQLPayload(body.GraphQL, func(value string) string { return value }); err != nil {
					return fmt.Errorf("请求 %q 的 GraphQL Variables 无法导出为 JSON：%w", item.Name, err)
				}
			}
		}
		if err := validateHTTPExport(item.Items, inherited); err != nil {
			return err
		}
	}
	return nil
}

func resolveExportAuth(collection *model.Collection, items []model.Item) {
	for _, item := range items {
		if item.Request != nil {
			item.Request.Auth = model.EffectiveAuth(item.Request.Auth, collection, item.ID)
		}
		resolveExportAuth(collection, item.Items)
	}
}

// ImportHTTPToCollection adds the requests of a parsed .http file to a
// collection as a folder.
func (a *Service) ImportHTTPToCollection(collectionID, parentID string, file model.HTTPFile) (model.Item, error) {
	if len(file.Requests) == 0 {
		return model.Item{}, errors.New("文件中没有可导入的请求")
	}
	name := strings.TrimSuffix(file.Name, filepath.Ext(file.Name))
	if name == "" {
		name = "导入的 .http"
	}
	folder := model.Item{
		ID:    idgen.New("fld_"),
		Kind:  "folder",
		Name:  name,
		Items: []model.Item{},
	}
	for _, parsed := range file.Requests {
		if parsed.Error != "" && parsed.URL == "" {
			continue
		}
		request := cloneRequestNewIDs(parsed.Request)
		NormalizeRequest(&request)
		request.Name = parsed.Name
		if request.Name == "" {
			request.Name = defaultRequestName(request)
		}
		folder.Items = append(folder.Items, model.Item{
			ID:      idgen.New("itm_"),
			Kind:    "request",
			Name:    request.Name,
			Request: &request,
		})
	}
	if len(folder.Items) == 0 {
		return model.Item{}, errors.New("文件中没有可导入的请求")
	}
	err := a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collectionID)
		if col == nil {
			return errors.New("集合不存在")
		}
		for _, v := range file.Variables {
			if v.Key == "" {
				continue
			}
			exists := false
			for _, existing := range col.Variables {
				if existing.Key == v.Key {
					exists = true
					break
				}
			}
			if !exists {
				col.Variables = append(col.Variables, model.KV{
					ID: idgen.New("v_"), Key: v.Key, Value: v.Value, Enabled: v.Enabled,
				})
			}
		}
		return store.InsertItem(&col.Items, parentID, folder, -1)
	}, collectionID)
	return model.CloneItem(folder), err
}
