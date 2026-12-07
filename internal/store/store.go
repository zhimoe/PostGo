// Package store persists the workspace, session and request history.
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

const (
	workspaceFile = "workspace.json"
	sessionFile   = "session.json"
	databaseFile  = "postgo.db"
	examplesDir   = "examples"
	demoHTTP      = "demo.http"
)

var (
	configBucket  = []byte("configuration")
	workspaceKey  = []byte("workspace")
	sessionKey    = []byte("session")
	historyBucket = []byte("history")
	summaryBucket = []byte("history-summaries")
)

// Store owns a workspace and its database.
type Store struct {
	mu      sync.RWMutex
	dir     string
	db      *bolt.DB
	data    model.Workspace
	codec   codec
	history historyIndex
}

// Open opens a store without encryption for embedded use and tests.
func Open(dir string) (*Store, error) {
	return open(dir, codec{})
}

// OpenProtected opens a desktop workspace using a key held by the system keyring.
func OpenProtected(dir string) (*Store, error) {
	codec, err := systemCodec(dir)
	if err != nil {
		return nil, err
	}
	return open(dir, codec)
}

// OpenWithPassphrase opens a workspace independent of the system keyring.
func OpenWithPassphrase(dir string, password []byte) (*Store, error) {
	codec, err := workspacePasswordCodec(dir, password)
	if err != nil {
		return nil, err
	}
	return open(dir, codec)
}

func open(dir string, codec codec) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	db, err := bolt.Open(filepath.Join(dir, databaseFile), 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, db: db, codec: codec}
	if err := s.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initialize() error {
	var files map[string][32]byte
	var corruptLegacy string
	migrationKey := []byte("legacy-migration")
	err := s.db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{configBucket, historyBucket, summaryBucket, collectionsBucket, environmentsBucket, sessionTabsBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		config := tx.Bucket(configBucket)
		var previous model.Workspace
		switch manifest := config.Get(manifestKey); {
		case manifest != nil:
			var err error
			s.data, err = s.loadEntities(tx, manifest)
			if err != nil {
				return err
			}
			previous = s.data
		case config.Get(workspaceKey) != nil:
			raw := config.Get(workspaceKey)
			if err := s.decode(configBucket, workspaceKey, raw, &s.data); err != nil {
				return err
			}
		default:
			files = map[string][32]byte{}
			var err error
			corruptLegacy, err = s.migrateLegacy(tx, files)
			if err != nil {
				return err
			}
		}
		if files != nil {
			if len(files) > 0 {
				if err := s.put(tx, configBucket, migrationKey, files); err != nil {
					return err
				}
			}
		} else if previous := config.Get(migrationKey); len(previous) != 0 {
			if err := s.decode(configBucket, migrationKey, previous, &files); err != nil {
				return err
			}
		}
		normalize(&s.data)
		pruneRecent(&s.data)
		if err := pruneHistory(tx, s.data.Settings.MaxHistory); err != nil {
			return err
		}
		if err := s.writeEntities(tx, previous, s.data); err != nil {
			return err
		}
		if err := config.Delete(workspaceKey); err != nil {
			return err
		}
		index, err := s.loadHistoryIndex(tx)
		s.history = index
		return err
	})
	if err != nil {
		return err
	}
	if corruptLegacy != "" {
		_ = os.Rename(corruptLegacy, corruptLegacy+".bad-"+time.Now().Format("20060102-150405"))
	}
	for name, fingerprint := range files {
		path := filepath.Join(s.dir, name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if sha256.Sum256(current) == fingerprint {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("cleanup migrated %s: %w", name, err)
			}
		}
	}
	if len(files) > 0 {
		_ = s.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket(configBucket).Delete(migrationKey)
		})
	}
	return nil
}

func (s *Store) migrateLegacy(tx *bolt.Tx, files map[string][32]byte) (string, error) {
	path := filepath.Join(s.dir, workspaceFile)
	raw, err := os.ReadFile(path)
	var corruptLegacy string
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.data = seedWorkspace()
	case err != nil:
		return "", err
	default:
		files[workspaceFile] = sha256.Sum256(raw)
		if err := json.Unmarshal(raw, &s.data); err != nil {
			if s.codec.aead == nil {
				corruptLegacy = path
			}
			s.data = seedWorkspace()
		}
	}
	for _, entry := range slices.Backward(s.data.History) {
		if entry.Error != "" {
			entry.Error = "请求失败（旧版历史）"
		}
		model.RedactHistory(&entry)
		if _, err := s.insertHistory(tx, entry); err != nil {
			return "", err
		}
	}
	s.data.History = nil
	session, err := os.ReadFile(filepath.Join(s.dir, sessionFile))
	if err == nil {
		files[sessionFile] = sha256.Sum256(session)
		return corruptLegacy, s.put(tx, configBucket, sessionKey, session)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return corruptLegacy, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Dir() string  { return s.dir }

// CheckExportPath protects workspace files from being replaced by user exports.
func (s *Store) CheckExportPath(path string) error {
	dir, err := filepath.EvalSymlinks(s.dir)
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	check := func(candidate string) error {
		parent, err := filepath.EvalSymlinks(filepath.Dir(candidate))
		if err != nil {
			return err
		}
		parent, err = filepath.Abs(parent)
		if err != nil {
			return err
		}
		target, _ := os.Stat(candidate)
		for _, reserved := range []string{databaseFile, workspaceFile, sessionFile, "key-id", passphraseSaltFile, "postgo.log", "postgo.log.1"} {
			if strings.EqualFold(dir, parent) && strings.EqualFold(filepath.Base(candidate), reserved) {
				return errors.New("目标文件由 PostGo 工作区使用")
			}
			if target != nil {
				if protected, err := os.Stat(filepath.Join(dir, reserved)); err == nil && os.SameFile(protected, target) {
					return errors.New("目标文件由 PostGo 工作区使用")
				}
			}
		}
		return nil
	}
	if err := check(path); err != nil {
		return err
	}
	// Resolve symlink chains (including dangling symlinks) so a symlink outside
	// the workspace cannot point to a non-existent reserved file inside s.dir.
	current := path
	for range 16 {
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			break
		}
		dest, err := os.Readlink(current)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(current), dest)
		}
		current = dest
		if err := check(current); err != nil {
			return err
		}
	}
	return nil
}

// Configuration returns workspace configuration without history.
func (s *Store) Configuration() model.Workspace {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return model.CloneWorkspace(s.data)
}

func (s *Store) Settings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.data.Settings
	out.TLSProfiles = slices.Clone(out.TLSProfiles)
	return out
}

// RequestScope returns an isolated snapshot of the values needed to send requests.
type RequestScope struct {
	Settings                                 model.Settings
	EnvironmentID                            string
	EnvironmentVars, CollectionVars, Globals []model.KV
	ItemAuth                                 map[string]model.Auth
}

func (s *Store) RequestScope(environmentID, collectionID string, exact bool) RequestScope {
	return s.RequestScopeForRun(environmentID, collectionID, exact, false)
}

func (s *Store) RequestScopeForRun(environmentID, collectionID string, exact, freezeAuth bool) RequestScope {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if environmentID == "" && !exact {
		environmentID = s.data.ActiveEnvironment
	}
	scope := RequestScope{
		Settings: s.data.Settings, EnvironmentID: environmentID,
		Globals: model.CloneKVs(s.data.Globals),
	}
	scope.Settings.TLSProfiles = slices.Clone(scope.Settings.TLSProfiles)
	for _, env := range s.data.Environments {
		if env.ID == environmentID {
			scope.EnvironmentVars = model.CloneKVs(env.Variables)
			break
		}
	}
	if collection := FindCollection(&s.data, collectionID); collection != nil {
		scope.CollectionVars = model.CloneKVs(collection.Variables)
		if freezeAuth {
			scope.ItemAuth = model.ItemAuthSnapshot(*collection)
		}
	}
	return scope
}

func (s *Store) EffectiveAuth(auth model.Auth, collectionID, itemID string) model.Auth {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return model.EffectiveAuth(auth, FindCollection(&s.data, collectionID), itemID)
}

// SavedRequest returns a clone of a single saved request without cloning the workspace.
func (s *Store) SavedRequest(collectionID, itemID string) (model.Request, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, item := FindRequest(&s.data, collectionID, itemID)
	if item == nil || item.Request == nil {
		return model.Request{}, false
	}
	return model.CloneRequest(*item.Request), true
}

// UpdateMeta updates manifest-level metadata (settings, globals, active environment,
// recent files) without cloning or diffing collections and environments.
func (s *Store) UpdateMeta(fn func(*model.Workspace) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.data
	next.Settings.TLSProfiles = slices.Clone(s.data.Settings.TLSProfiles)
	next.Globals = model.CloneKVs(s.data.Globals)
	next.RecentHTTP = slices.Clone(s.data.RecentHTTP)
	if err := fn(&next); err != nil {
		return err
	}
	normalize(&next)
	manifest := manifestFor(next)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if next.Settings.MaxHistory != s.data.Settings.MaxHistory {
			if err := pruneHistory(tx, next.Settings.MaxHistory); err != nil {
				return err
			}
		}
		return s.put(tx, configBucket, manifestKey, manifest)
	}); err != nil {
		return fmt.Errorf("save workspace: %w", err)
	}
	s.data.Version = next.Version
	s.data.Settings = next.Settings
	s.data.ActiveEnvironment = next.ActiveEnvironment
	s.data.Globals = next.Globals
	s.data.RecentHTTP = next.RecentHTTP
	s.history.trim(next.Settings.MaxHistory)
	return nil
}

// Update commits a candidate configuration before publishing it.
func (s *Store) Update(fn func(*model.Workspace) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := model.CloneWorkspace(s.data)
	if err := fn(&next); err != nil {
		return err
	}
	next.History = nil
	normalize(&next)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if next.Settings.MaxHistory != s.data.Settings.MaxHistory {
			if err := pruneHistory(tx, next.Settings.MaxHistory); err != nil {
				return err
			}
		}
		return s.writeEntities(tx, s.data, next)
	}); err != nil {
		return fmt.Errorf("save workspace: %w", err)
	}
	s.data = next
	s.history.trim(next.Settings.MaxHistory)
	return nil
}

// AddRecentHTTP puts path first in the recent .http files.
func (s *Store) AddRecentHTTP(path string) error {
	return s.UpdateMeta(func(w *model.Workspace) error {
		w.RecentHTTP = pushRecent(w.RecentHTTP, path)
		return nil
	})
}

// RemoveRecentHTTP forgets a recent .http file.
func (s *Store) RemoveRecentHTTP(path string) error {
	return s.UpdateMeta(func(w *model.Workspace) error {
		w.RecentHTTP = slices.DeleteFunc(w.RecentHTTP, func(p string) bool { return p == path })
		return nil
	})
}

func pruneRecent(w *model.Workspace) {
	kept := make([]string, 0, len(w.RecentHTTP))
	for _, path := range w.RecentHTTP {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			kept = append(kept, path)
		}
	}
	w.RecentHTTP = kept
}

func pushRecent(paths []string, path string) []string {
	paths = slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p == path })
	return append([]string{path}, paths...)
}

func normalize(w *model.Workspace) {
	if w.Version == 0 {
		w.Version = 1
	}
	if w.Settings.TimeoutSec <= 0 {
		w.Settings.TimeoutSec = 30
	}
	if w.Settings.MaxHistory <= 0 {
		w.Settings.MaxHistory = 200
	}
	switch w.Settings.Theme {
	case "light", "dark", "system":
	default:
		w.Settings.Theme = "system"
	}
	if w.Collections == nil {
		w.Collections = []model.Collection{}
	}
	if w.Environments == nil {
		w.Environments = []model.Environment{}
	}
	if w.Globals == nil {
		w.Globals = []model.KV{}
	}
	if w.RecentHTTP == nil {
		w.RecentHTTP = []string{}
	}
}

// WriteAtomic replaces a user file after its new contents are on disk.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	_, err := WriteAtomicFrom(path, bytes.NewReader(data), perm)
	return err
}

// WriteAtomicFrom streams to a temporary file and replaces the destination
// only after a successful copy and flush.
func WriteAtomicFrom(path string, source io.Reader, perm os.FileMode) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	written, err := io.Copy(tmp, source)
	if err != nil {
		_ = tmp.Close()
		return written, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return written, err
	}
	if err := tmp.Close(); err != nil {
		return written, err
	}
	return written, os.Rename(name, path)
}

func seedWorkspace() model.Workspace {
	w := model.Workspace{
		Version: 1,
		Settings: model.Settings{
			TimeoutSec:      30,
			FollowRedirects: true,
			VerifyTLS:       true,
			Theme:           "system",
			MaxHistory:      200,
		},
		ActiveEnvironment: "env_demo",
		Globals:           []model.KV{},
		History:           []model.HistoryEntry{},
		RecentHTTP:        []string{},
	}
	env := model.Environment{
		ID:   "env_demo",
		Name: "示例环境",
		Variables: []model.KV{
			{ID: "v_base", Key: "baseUrl", Value: "https://httpbin.org", Enabled: true},
			{ID: "v_token", Key: "token", Value: "demo-token", Enabled: true},
		},
	}
	col := model.Collection{
		ID:          "col_demo",
		Name:        "示例",
		Description: "PostGo 的示例请求，可直接发送或修改。",
		Variables:   []model.KV{},
		Items: []model.Item{
			{
				ID:   "item_demo_get",
				Kind: "request",
				Name: "GET 请求",
				Request: &model.Request{
					ID:      "req_demo_get",
					Name:    "GET 请求",
					Method:  "GET",
					URL:     "https://httpbin.org/get?from=postgo",
					Params:  []model.KV{{ID: "p_demo", Key: "from", Value: "postgo", Enabled: true}},
					Headers: []model.KV{},
					Body:    model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}},
					Auth:    model.Auth{Type: "none"},
				},
			},
			{
				ID:   "item_demo_post",
				Kind: "request",
				Name: "POST JSON",
				Request: &model.Request{
					ID:     "req_demo_post",
					Name:   "POST JSON",
					Method: "POST",
					URL:    "https://httpbin.org/post",
					Params: []model.KV{},
					Headers: []model.KV{
						{ID: "h_demo", Key: "Content-Type", Value: "application/json", Enabled: true},
					},
					Body: model.Body{
						Type:       "raw",
						Lang:       "json",
						Raw:        "{\n  \"name\": \"PostGo\",\n  \"ok\": true\n}",
						FormData:   []model.KV{},
						URLEncoded: []model.KV{},
					},
					Auth: model.Auth{Type: "none"},
				},
			},
			{
				ID:   "item_demo_vars",
				Kind: "folder",
				Name: "环境变量",
				Items: []model.Item{
					{
						ID:   "item_demo_headers",
						Kind: "request",
						Name: "变量与请求头",
						Request: &model.Request{
							ID:      "req_demo_headers",
							Name:    "变量与请求头",
							Method:  "GET",
							URL:     "{{baseUrl}}/headers",
							Params:  []model.KV{},
							Headers: []model.KV{{ID: "h_token", Key: "X-Demo-Token", Value: "{{token}}", Enabled: true}},
							Body:    model.Body{Type: "none", FormData: []model.KV{}, URLEncoded: []model.KV{}},
							Auth:    model.Auth{Type: "none"},
						},
					},
				},
			},
		},
	}
	w.Collections = []model.Collection{col}
	w.Environments = []model.Environment{env}
	return w
}

// WriteDemoHTTP writes the example .http file on first run and records it.
func (s *Store) WriteDemoHTTP() error {
	dir := filepath.Join(s.dir, examplesDir)
	path := filepath.Join(dir, demoHTTP)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		content := strings.Join([]string{
			"@baseUrl = https://httpbin.org",
			"",
			"### 获取请求信息",
			"# @name getRequest",
			"GET {{baseUrl}}/get?hello=world",
			"Accept: application/json",
			"",
			"### 提交 JSON",
			"# @name postJson",
			"POST {{baseUrl}}/post",
			"Content-Type: application/json",
			"",
			"{",
			"  \"name\": \"PostGo\",",
			"  \"ok\": true",
			"}",
			"",
		}, "\n")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return s.AddRecentHTTP(path)
}

// FindCollection returns the collection with id.
func FindCollection(w *model.Workspace, id string) *model.Collection {
	for i := range w.Collections {
		if w.Collections[i].ID == id {
			return &w.Collections[i]
		}
	}
	return nil
}

// FindItem returns the item with id anywhere in items.
func FindItem(items []model.Item, id string) *model.Item {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
		if it := FindItem(items[i].Items, id); it != nil {
			return it
		}
	}
	return nil
}

// FindRequest returns the collection and item holding a request.
func FindRequest(w *model.Workspace, collectionID, itemID string) (*model.Collection, *model.Item) {
	col := FindCollection(w, collectionID)
	if col == nil {
		return nil, nil
	}
	return col, FindItem(col.Items, itemID)
}

// RemoveItem removes and returns the item with id anywhere in items.
func RemoveItem(items *[]model.Item, id string) (*model.Item, bool) {
	for i := range *items {
		if (*items)[i].ID == id {
			removed := model.CloneItem((*items)[i])
			*items = slices.Delete(*items, i, i+1)
			return &removed, true
		}
		if removed, ok := RemoveItem(&(*items)[i].Items, id); ok {
			return removed, true
		}
	}
	return nil, false
}

// InsertItem puts item under parentID, or at the root of items when parentID
// is empty. index < 0 appends.
func InsertItem(items *[]model.Item, parentID string, item model.Item, index int) error {
	if parentID == "" {
		insert(items, item, index)
		return nil
	}
	parent := FindItem(*items, parentID)
	if parent == nil {
		return fmt.Errorf("folder %q not found", parentID)
	}
	if parent.Kind != "folder" {
		return errors.New("the target is not a folder")
	}
	insert(&parent.Items, item, index)
	return nil
}

func insert(items *[]model.Item, item model.Item, index int) {
	if index < 0 || index > len(*items) {
		*items = append(*items, item)
		return
	}
	*items = slices.Insert(*items, index, item)
}

// ContainsItem reports whether root, or anything inside it, has id.
func ContainsItem(root model.Item, id string) bool {
	if root.ID == id {
		return true
	}
	for _, child := range root.Items {
		if ContainsItem(child, id) {
			return true
		}
	}
	return false
}
