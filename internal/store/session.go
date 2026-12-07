package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"slices"

	bolt "go.etcd.io/bbolt"
)

var (
	sessionIndexKey   = []byte("session-index-v1")
	sessionTabsBucket = []byte("session-tabs")
)

const maxSessionSize = 16 << 20

type sessionTab struct {
	ID   string `json:"id"`
	Size int    `json:"size"`
}

type sessionIndex struct {
	Layout jsontext.Value `json:"layout"`
	Tabs   []sessionTab   `json:"tabs"`
}

// SessionDelta describes one atomic layout change and the tabs whose JSON changed.
// Order contains the complete set of live tab IDs.
type SessionDelta struct {
	Layout  string            `json:"layout"`
	Order   []string          `json:"order"`
	Changed map[string]string `json:"changed"`
}

func (s *Store) readSessionIndex(tx *bolt.Tx) (index sessionIndex, err error) {
	if raw := tx.Bucket(configBucket).Get(sessionIndexKey); raw != nil {
		err = s.decode(configBucket, sessionIndexKey, raw, &index)
	}
	return
}

func (s *Store) UpdateSession(delta SessionDelta) error {
	if len(delta.Layout) > maxSessionSize {
		return errors.New("会话数据过大")
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(delta.Layout), &fields); err != nil || fields == nil || fields["tabs"] != nil {
		return errors.New("会话布局无效")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		previous, err := s.readSessionIndex(tx)
		if err != nil {
			return err
		}
		remaining := make(map[string]int, len(previous.Tabs))
		for _, tab := range previous.Tabs {
			remaining[tab.ID] = tab.Size
		}
		next := sessionIndex{Layout: jsontext.Value(delta.Layout), Tabs: make([]sessionTab, 0, len(delta.Order))}
		seen := make(map[string]bool, len(delta.Order))
		updated := 0
		total := len(delta.Layout) + len(delta.Order) + len(`,"tabs":[]`)
		for _, id := range delta.Order {
			if id == "" || seen[id] {
				return errors.New("会话标签页 ID 无效")
			}
			seen[id] = true
			size, existing := remaining[id]
			delete(remaining, id)
			if raw, changed := delta.Changed[id]; changed {
				size = len(raw)
				if size > maxSessionSize-total {
					return errors.New("会话数据过大")
				}
				var tab struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal([]byte(raw), &tab); err != nil || id != tab.ID {
					return errors.New("会话标签页无效")
				}
				key := sha256.Sum256([]byte(id))
				if err := s.put(tx, sessionTabsBucket, key[:], jsontext.Value(raw)); err != nil {
					return err
				}
				updated++
			} else if !existing {
				return errors.New("会话标签页缺少内容")
			}
			total += size
			if total > maxSessionSize {
				return errors.New("会话数据过大")
			}
			next.Tabs = append(next.Tabs, sessionTab{ID: id, Size: size})
		}
		if updated != len(delta.Changed) {
			return errors.New("会话包含未登记的标签页")
		}
		if updated == 0 && slices.Equal(previous.Tabs, next.Tabs) && bytes.Equal(previous.Layout, next.Layout) {
			return nil
		}
		for id := range remaining {
			key := sha256.Sum256([]byte(id))
			if err := tx.Bucket(sessionTabsBucket).Delete(key[:]); err != nil {
				return err
			}
		}
		if err := s.put(tx, configBucket, sessionIndexKey, next); err != nil {
			return err
		}
		return tx.Bucket(configBucket).Delete(sessionKey)
	})
}

// LoadSession returns a single document for the frontend and portable backup.
func (s *Store) LoadSession() (data []byte, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		data, err = s.loadSession(tx)
		return err
	})
	return
}

func (s *Store) loadSession(tx *bolt.Tx) ([]byte, error) {
	index, err := s.readSessionIndex(tx)
	if err != nil {
		return nil, err
	}
	if index.Layout == nil {
		var legacy []byte
		if raw := tx.Bucket(configBucket).Get(sessionKey); raw != nil {
			err = s.decode(configBucket, sessionKey, raw, &legacy)
		}
		return legacy, err
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(index.Layout, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("会话布局无效")
	}
	tabs := make([]jsontext.Value, 0, len(index.Tabs))
	for _, tab := range index.Tabs {
		key := sha256.Sum256([]byte(tab.ID))
		var raw jsontext.Value
		if err := s.loadEntity(tx, sessionTabsBucket, string(key[:]), &raw); err != nil {
			return nil, err
		}
		tabs = append(tabs, raw)
	}
	raw, err := json.Marshal(tabs)
	if err != nil {
		return nil, err
	}
	fields["tabs"] = raw
	return json.Marshal(fields, json.Deterministic(true))
}

// SaveSession replaces a complete session, for programmatic callers.
func (s *Store) SaveSession(data []byte) error {
	return s.db.Update(func(tx *bolt.Tx) error { return s.replaceSession(tx, data) })
}

func (s *Store) replaceSession(tx *bolt.Tx, data []byte) error {
	if err := tx.DeleteBucket(sessionTabsBucket); err != nil {
		return err
	}
	if _, err := tx.CreateBucket(sessionTabsBucket); err != nil {
		return err
	}
	if err := tx.Bucket(configBucket).Delete(sessionIndexKey); err != nil {
		return err
	}
	return s.put(tx, configBucket, sessionKey, data)
}
