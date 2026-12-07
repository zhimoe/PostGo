package store

import (
	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

var cookieKey = []byte("cookies")

func (s *Store) LoadCookies() (records []model.StoredCookie, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		records, err = s.loadCookies(tx)
		return err
	})
	return
}

func (s *Store) loadCookies(tx *bolt.Tx) (records []model.StoredCookie, err error) {
	if raw := tx.Bucket(configBucket).Get(cookieKey); raw != nil {
		err = s.decode(configBucket, cookieKey, raw, &records)
	}
	return
}

func (s *Store) SaveCookies(records []model.StoredCookie) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return s.put(tx, configBucket, cookieKey, records)
	})
}
