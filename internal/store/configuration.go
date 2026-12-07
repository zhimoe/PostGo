package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

var (
	manifestKey        = []byte("entity-manifest-v1")
	collectionsBucket  = []byte("collections")
	environmentsBucket = []byte("environments")
)

type entityManifest struct {
	Version           int            `json:"version"`
	CollectionKeys    []string       `json:"collectionKeys"`
	EnvironmentKeys   []string       `json:"environmentKeys"`
	ActiveEnvironment string         `json:"activeEnvironment"`
	Globals           []model.KV     `json:"globals"`
	RecentHTTP        []string       `json:"recentHttp"`
	Settings          model.Settings `json:"settings"`
}

func (s *Store) loadEntities(tx *bolt.Tx, raw []byte) (model.Workspace, error) {
	var manifest entityManifest
	if err := s.decode(configBucket, manifestKey, raw, &manifest); err != nil {
		return model.Workspace{}, err
	}
	w := model.Workspace{
		Version: manifest.Version, Collections: make([]model.Collection, len(manifest.CollectionKeys)),
		Environments:      make([]model.Environment, len(manifest.EnvironmentKeys)),
		ActiveEnvironment: manifest.ActiveEnvironment, Globals: manifest.Globals,
		RecentHTTP: manifest.RecentHTTP, Settings: manifest.Settings,
	}
	for i, key := range manifest.CollectionKeys {
		if err := s.loadEntity(tx, collectionsBucket, key, &w.Collections[i]); err != nil {
			return model.Workspace{}, err
		}
	}
	for i, key := range manifest.EnvironmentKeys {
		if err := s.loadEntity(tx, environmentsBucket, key, &w.Environments[i]); err != nil {
			return model.Workspace{}, err
		}
	}
	return w, nil
}

func (s *Store) loadEntity(tx *bolt.Tx, bucket []byte, key string, value any) error {
	raw := tx.Bucket(bucket).Get([]byte(key))
	if raw == nil {
		return fmt.Errorf("工作区缺少 %s 记录", bucket)
	}
	return s.decode(bucket, []byte(key), raw, value)
}

func (s *Store) Collections() []model.Collection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return model.CloneCollections(s.data.Collections)
}

func (s *Store) Collection(id string) (model.Collection, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if collection := FindCollection(&s.data, id); collection != nil {
		return model.CloneCollection(*collection), true
	}
	return model.Collection{}, false
}

func (s *Store) Environment(id string) (model.Environment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, env := range s.data.Environments {
		if env.ID == id {
			return model.CloneEnvironment(env), true
		}
	}
	return model.Environment{}, false
}

func (s *Store) EnvironmentData() model.EnvironmentData {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := model.EnvironmentData{
		Environments: make([]model.Environment, len(s.data.Environments)),
		Active:       s.data.ActiveEnvironment, Globals: model.CloneKVs(s.data.Globals),
	}
	for i, env := range s.data.Environments {
		out.Environments[i] = model.CloneEnvironment(env)
	}
	return out
}

func manifestFor(w model.Workspace) entityManifest {
	return entityManifest{
		Version:           w.Version,
		CollectionKeys:    entityKeys(w.Collections, func(c model.Collection) string { return c.ID }),
		EnvironmentKeys:   entityKeys(w.Environments, func(e model.Environment) string { return e.ID }),
		ActiveEnvironment: w.ActiveEnvironment, Globals: w.Globals, RecentHTTP: w.RecentHTTP,
		Settings: w.Settings,
	}
}

func entityKeys[T any](entities []T, idOf func(T) string) []string {
	keys := make([]string, len(entities))
	occurrences := make(map[string]int, len(entities))
	for i, entity := range entities {
		id := idOf(entity)
		// The ordinal preserves legacy duplicate IDs without coalescing rows.
		keys[i] = entityKey(id, occurrences[id])
		occurrences[id]++
	}
	return keys
}

func entityKey(id string, ordinal int) string {
	digest := sha256.Sum256([]byte(id))
	return hex.EncodeToString(digest[:]) + ":" + strconv.Itoa(ordinal)
}

func (s *Store) writeEntities(tx *bolt.Tx, previous, next model.Workspace) error {
	before, after := manifestFor(previous), manifestFor(next)
	if err := updateEntityRows(s, tx, collectionsBucket, before.CollectionKeys, after.CollectionKeys, previous.Collections, next.Collections); err != nil {
		return err
	}
	if err := updateEntityRows(s, tx, environmentsBucket, before.EnvironmentKeys, after.EnvironmentKeys, previous.Environments, next.Environments); err != nil {
		return err
	}
	if !reflect.DeepEqual(before, after) || tx.Bucket(configBucket).Get(manifestKey) == nil {
		return s.put(tx, configBucket, manifestKey, after)
	}
	return nil
}

func updateEntityRows[T any](s *Store, tx *bolt.Tx, bucket []byte, before, after []string, previous, next []T) error {
	remaining := make(map[string]int, len(before))
	for i, key := range before {
		remaining[key] = i
	}
	for i, key := range after {
		p, exists := remaining[key]
		delete(remaining, key)
		if !exists || !reflect.DeepEqual(previous[p], next[i]) {
			if err := s.put(tx, bucket, []byte(key), next[i]); err != nil {
				return err
			}
		}
	}
	for key := range remaining {
		if err := tx.Bucket(bucket).Delete([]byte(key)); err != nil {
			return err
		}
	}
	return nil
}

// EditCollections clones at most the selected collections and commits them together.
// The callback may edit contents. Collection membership and order belong to Update.
func (s *Store) EditCollections(fn func(*model.Workspace) error, ids ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	indexes := make([]int, 0, len(ids))
	scoped := model.Workspace{Collections: make([]model.Collection, 0, len(ids))}
	for _, id := range ids {
		index := slices.IndexFunc(s.data.Collections, func(c model.Collection) bool { return c.ID == id })
		if index >= 0 && !slices.Contains(indexes, index) {
			indexes = append(indexes, index)
			scoped.Collections = append(scoped.Collections, model.CloneCollection(s.data.Collections[index]))
		}
	}
	if err := fn(&scoped); err != nil {
		return err
	}
	if len(scoped.Collections) != len(indexes) {
		return errors.New("集合编辑改变了工作区的集合列表")
	}
	// FindCollection always selects the first occurrence of an ID.
	keys := entityKeys(scoped.Collections, func(c model.Collection) string { return c.ID })
	for i, index := range indexes {
		if scoped.Collections[i].ID != s.data.Collections[index].ID {
			return errors.New("集合编辑改变了集合 ID")
		}
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		for i, collection := range scoped.Collections {
			if err := s.put(tx, collectionsBucket, []byte(keys[i]), collection); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for i, index := range indexes {
		s.data.Collections[index] = scoped.Collections[i]
	}
	return nil
}

func (s *Store) EditEnvironment(id string, edit func(*model.Environment)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := slices.IndexFunc(s.data.Environments, func(e model.Environment) bool { return e.ID == id })
	if index < 0 {
		return errors.New("环境不存在")
	}
	env := model.CloneEnvironment(s.data.Environments[index])
	edit(&env)
	if env.ID != id {
		return errors.New("环境编辑改变了 ID")
	}
	key := entityKey(id, 0)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return s.put(tx, environmentsBucket, []byte(key), env)
	}); err != nil {
		return err
	}
	s.data.Environments[index] = env
	return nil
}
