// Package workspace manages collections, requests and environments independently of the desktop bridge.
package workspace

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/store"
)

type Service struct{ store *store.Store }

func New(st *store.Store) *Service { return &Service{store: st} }

// Collections returns the collection tree.
func (a *Service) Collections() []model.Collection {
	return a.store.Collections()
}

// EnvironmentData returns environments, the active one and globals.
func (a *Service) EnvironmentData() model.EnvironmentData {
	return a.store.EnvironmentData()
}

// CreateCollection adds a collection.
func (a *Service) CreateCollection(name string) (model.Collection, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "新建集合"
	}
	col := model.Collection{
		ID:        idgen.New("col_"),
		Name:      name,
		Variables: []model.KV{},
		Items:     []model.Item{},
	}
	err := a.store.Update(func(w *model.Workspace) error {
		w.Collections = append(w.Collections, col)
		return nil
	})
	return model.CloneCollection(col), err
}

// UpdateCollection changes a collection's name, description and variables.
func (a *Service) UpdateCollection(collection model.Collection) (model.Collection, error) {
	var result model.Collection
	err := a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collection.ID)
		if col == nil {
			return errors.New("集合不存在")
		}
		name := strings.TrimSpace(collection.Name)
		if name != "" {
			col.Name = name
		}
		col.Description = collection.Description
		col.Variables = normalizeVars(collection.Variables)
		result = model.CloneCollection(*col)
		return nil
	}, collection.ID)
	return result, err
}

// DeleteCollection removes a collection.
func (a *Service) DeleteCollection(id string) error {
	return a.store.Update(func(w *model.Workspace) error {
		for i := range w.Collections {
			if w.Collections[i].ID == id {
				w.Collections = slices.Delete(w.Collections, i, i+1)
				return nil
			}
		}
		return errors.New("集合不存在")
	})
}

// CreateFolder adds a folder to a collection or another folder.
func (a *Service) CreateFolder(collectionID, parentID, name string) (model.Item, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "新建文件夹"
	}
	item := model.Item{ID: idgen.New("fld_"), Kind: "folder", Name: name, Items: []model.Item{}}
	err := a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collectionID)
		if col == nil {
			return errors.New("集合不存在")
		}
		return store.InsertItem(&col.Items, parentID, item, -1)
	}, collectionID)
	return model.CloneItem(item), err
}

// CreateRequest adds a request to a collection or folder.
func (a *Service) CreateRequest(collectionID, parentID string, request model.Request) (model.CreatedRequest, error) {
	NormalizeRequest(&request)
	request.ID = idgen.New("req_")
	if strings.TrimSpace(request.Name) == "" {
		request.Name = defaultRequestName(request)
	}
	item := model.Item{
		ID:      idgen.New("itm_"),
		Kind:    "request",
		Name:    request.Name,
		Request: &request,
	}
	err := a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collectionID)
		if col == nil {
			return errors.New("集合不存在")
		}
		return store.InsertItem(&col.Items, parentID, item, -1)
	}, collectionID)
	return model.CreatedRequest{ItemID: item.ID, Request: model.CloneRequest(request)}, err
}

// UpdateRequest saves an existing request.
func (a *Service) UpdateRequest(collectionID, itemID string, request model.Request) error {
	NormalizeRequest(&request)
	return a.store.EditCollections(func(w *model.Workspace) error {
		_, item := store.FindRequest(w, collectionID, itemID)
		if item == nil || item.Request == nil {
			return errors.New("请求不存在")
		}
		request.ID = item.Request.ID
		if strings.TrimSpace(request.Name) == "" {
			request.Name = defaultRequestName(request)
		}
		*item.Request = request
		item.Name = request.Name
		return nil
	}, collectionID)
}

// RenameItem renames a request or folder.
func (a *Service) RenameItem(collectionID, itemID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("名称不能为空")
	}
	return a.store.EditCollections(func(w *model.Workspace) error {
		_, item := store.FindRequest(w, collectionID, itemID)
		if item == nil {
			return errors.New("项目不存在")
		}
		item.Name = name
		if item.Request != nil {
			item.Request.Name = name
		}
		return nil
	}, collectionID)
}

// DeleteItem removes a request or folder.
func (a *Service) DeleteItem(collectionID, itemID string) error {
	return a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collectionID)
		if col == nil {
			return errors.New("集合不存在")
		}
		if _, ok := store.RemoveItem(&col.Items, itemID); !ok {
			return errors.New("项目不存在")
		}
		return nil
	}, collectionID)
}

// DuplicateItem copies a request or folder next to the original.
func (a *Service) DuplicateItem(collectionID, itemID string) (model.Item, error) {
	var copyItem model.Item
	err := a.store.EditCollections(func(w *model.Workspace) error {
		col := store.FindCollection(w, collectionID)
		if col == nil {
			return errors.New("集合不存在")
		}
		parent, index, item := locateItem(&col.Items, itemID)
		if item == nil {
			return errors.New("项目不存在")
		}
		copyItem = cloneItemNewIDs(*item)
		copyItem.Name = copyItem.Name + " 副本"
		if copyItem.Request != nil {
			copyItem.Request.Name = copyItem.Name
		}
		*parent = slices.Insert(*parent, index+1, copyItem)
		return nil
	}, collectionID)
	return model.CloneItem(copyItem), err
}

// MoveItem moves an item within or between collections.
func (a *Service) MoveItem(srcCollectionID, itemID, dstCollectionID, parentID string, index int) error {
	return a.store.EditCollections(func(w *model.Workspace) error {
		src := store.FindCollection(w, srcCollectionID)
		dst := store.FindCollection(w, dstCollectionID)
		if src == nil || dst == nil {
			return errors.New("集合不存在")
		}
		item := store.FindItem(src.Items, itemID)
		if item == nil {
			return errors.New("项目不存在")
		}
		if srcCollectionID == dstCollectionID && item.Kind == "folder" && parentID != "" && store.ContainsItem(*item, parentID) {
			return errors.New("不能把文件夹移动到它自己里面")
		}
		if parentID != "" {
			target := store.FindItem(dst.Items, parentID)
			if target == nil {
				return errors.New("目标文件夹不存在")
			}
			if target.Kind != "folder" {
				return errors.New("目标不是文件夹")
			}
		}
		srcParentID, srcIndex := parentOf(src.Items, itemID)
		removed, ok := store.RemoveItem(&src.Items, itemID)
		if !ok {
			return errors.New("项目不存在")
		}
		if srcCollectionID == dstCollectionID && srcParentID == parentID && srcIndex >= 0 && srcIndex < index {
			index--
		}
		return store.InsertItem(&dst.Items, parentID, *removed, index)
	}, srcCollectionID, dstCollectionID)
}

// SaveEnvironment creates or updates an environment.
func (a *Service) SaveEnvironment(env model.Environment) (model.Environment, error) {
	env.Name = strings.TrimSpace(env.Name)
	if env.Name == "" {
		env.Name = "新建环境"
	}
	env.Variables = normalizeVars(env.Variables)
	if env.ID != "" {
		err := a.store.EditEnvironment(env.ID, func(current *model.Environment) {
			current.Name, current.Variables = env.Name, env.Variables
		})
		return model.CloneEnvironment(env), err
	}
	env.ID = idgen.New("env_")
	err := a.store.Update(func(w *model.Workspace) error {
		w.Environments = append(w.Environments, env)
		return nil
	})
	return model.CloneEnvironment(env), err
}

// DeleteEnvironment removes an environment.
func (a *Service) DeleteEnvironment(id string) error {
	return a.store.Update(func(w *model.Workspace) error {
		for i := range w.Environments {
			if w.Environments[i].ID == id {
				w.Environments = slices.Delete(w.Environments, i, i+1)
				if w.ActiveEnvironment == id {
					w.ActiveEnvironment = ""
				}
				return nil
			}
		}
		return errors.New("环境不存在")
	})
}

// SetActiveEnvironment chooses the variables environment.
func (a *Service) SetActiveEnvironment(id string) error {
	return a.store.UpdateMeta(func(w *model.Workspace) error {
		if id == "" {
			w.ActiveEnvironment = ""
			return nil
		}
		for _, env := range w.Environments {
			if env.ID == id {
				w.ActiveEnvironment = id
				return nil
			}
		}
		return errors.New("环境不存在")
	})
}

// SaveGlobals replaces the global variables.
func (a *Service) SaveGlobals(vars []model.KV) error {
	vars = normalizeVars(vars)
	return a.store.UpdateMeta(func(w *model.Workspace) error {
		w.Globals = vars
		return nil
	})
}

func NormalizeRequest(r *model.Request) {
	r.Method = strings.ToUpper(strings.TrimSpace(r.Method))
	if r.Method == "" {
		r.Method = "GET"
	}
	r.URL = strings.TrimSpace(r.URL)
	r.Params = normalizeVars(r.Params)
	r.Headers = normalizeVars(r.Headers)
	switch r.Body.Type {
	case "":
		r.Body.Type = "none"
	case "raw":
		if r.Body.Lang == "" {
			r.Body.Lang = "text"
		}
	case "formdata":
		r.Body.FormData = normalizeRows(r.Body.FormData)
	case "urlencoded":
		r.Body.URLEncoded = normalizeRows(r.Body.URLEncoded)
	}
	if r.Auth.Type == "" {
		r.Auth.Type = "none"
	}
}

func normalizeVars(rows []model.KV) []model.KV {
	out := make([]model.KV, len(rows))
	for i, row := range rows {
		if row.ID == "" {
			row.ID = idgen.New("kv_")
		}
		out[i] = row
	}
	return out
}

func normalizeRows(rows []model.KV) []model.KV {
	out := make([]model.KV, len(rows))
	for i, row := range rows {
		if row.ID == "" {
			row.ID = idgen.New("row_")
		}
		if row.Kind == "" {
			row.Kind = "text"
		}
		out[i] = row
	}
	return out
}

func defaultRequestName(r model.Request) string {
	if u, err := url.Parse(r.URL); err == nil && u.Path != "" {
		return r.Method + " " + u.Path
	}
	if r.URL != "" {
		return r.Method + " " + r.URL
	}
	return "新建请求"
}

func locateItem(items *[]model.Item, id string) (*[]model.Item, int, *model.Item) {
	for i := range *items {
		if (*items)[i].ID == id {
			return items, i, &(*items)[i]
		}
		if parent, index, item := locateItem(&(*items)[i].Items, id); item != nil {
			return parent, index, item
		}
	}
	return nil, -1, nil
}

func parentOf(items []model.Item, id string) (string, int) {
	var walk func(items []model.Item, parentID string) (string, int)
	walk = func(items []model.Item, parentID string) (string, int) {
		for i := range items {
			if items[i].ID == id {
				return parentID, i
			}
			if parent, index := walk(items[i].Items, items[i].ID); index >= 0 {
				return parent, index
			}
		}
		return "", -1
	}
	return walk(items, "")
}

func cloneItemNewIDs(item model.Item) model.Item {
	item = model.CloneItem(item)
	assignItemIDs(&item)
	return item
}

func assignItemIDs(item *model.Item) {
	if item.Kind == "folder" {
		item.ID = idgen.New("fld_")
		for i := range item.Items {
			assignItemIDs(&item.Items[i])
		}
		return
	}
	item.ID = idgen.New("itm_")
	if item.Request != nil {
		assignRequestIDs(item.Request)
	}
}

func cloneRequestNewIDs(r model.Request) model.Request {
	r = model.CloneRequest(r)
	assignRequestIDs(&r)
	return r
}

func assignRequestIDs(r *model.Request) {
	r.ID = idgen.New("req_")
	for i := range r.Params {
		r.Params[i].ID = idgen.New("p_")
	}
	for i := range r.Headers {
		r.Headers[i].ID = idgen.New("h_")
	}
	for i := range r.Body.FormData {
		r.Body.FormData[i].ID = idgen.New("f_")
	}
	for i := range r.Body.URLEncoded {
		r.Body.URLEncoded[i].ID = idgen.New("f_")
	}
}
