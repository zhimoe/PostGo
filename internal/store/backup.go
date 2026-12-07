package store

import (
	"crypto/rand"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"

	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

const (
	backupMagic    = "POSTGO-BACKUP\x01"
	backupSaltSize = 16
	maxBackupSize  = 256 << 20
)

type workspaceBackup struct {
	Workspace model.Workspace      `json:"workspace"`
	Session   []byte               `json:"session"`
	Cookies   []model.StoredCookie `json:"cookies"`
}

// ExportBackup writes a portable encrypted copy independently of the keyring.
func (s *Store) ExportBackup(path, password string) error {
	if err := s.CheckExportPath(path); err != nil {
		return err
	}
	if len(password) < 8 {
		return errors.New("备份密码至少需要 8 字节")
	}
	salt := make([]byte, backupSaltSize)
	rand.Read(salt)
	encrypted, err := passwordCodec([]byte(password), salt)
	if err != nil {
		return err
	}
	data, err := s.captureBackup()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	header := append([]byte(backupMagic), salt...)
	if len(raw)+len(header)+encrypted.aead.Overhead() > maxBackupSize {
		return errors.New("工作区备份超过 256 MiB")
	}
	payload := encrypted.aead.Seal(nil, nil, raw, header)
	return WriteAtomic(path, append(header, payload...), 0o600)
}

func (s *Store) captureBackup() (workspaceBackup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	backup := workspaceBackup{Workspace: model.CloneWorkspace(s.data)}
	backup.Workspace.History = nil
	err := s.db.View(func(tx *bolt.Tx) error {
		cookies, err := s.loadCookies(tx)
		if err != nil {
			return err
		}
		backup.Cookies = cookies
		backup.Session, err = s.loadSession(tx)
		if err != nil {
			return err
		}
		cursor := tx.Bucket(historyBucket).Cursor()
		for key, raw := cursor.Last(); key != nil; key, raw = cursor.Prev() {
			var entry model.HistoryEntry
			if err := s.decode(historyBucket, key, raw, &entry); err != nil {
				return err
			}
			backup.Workspace.History = append(backup.Workspace.History, entry)
		}
		return nil
	})
	return backup, err
}

// RestoreBackup authenticates the archive before replacing the workspace in one transaction.
func (s *Store) RestoreBackup(path, password string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxBackupSize+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBackupSize {
		return errors.New("工作区备份超过 256 MiB")
	}
	headerLen := len(backupMagic) + backupSaltSize
	if len(raw) < headerLen || string(raw[:len(backupMagic)]) != backupMagic {
		return errors.New("无法识别 PostGo 工作区备份")
	}
	header := raw[:headerLen]
	encrypted, err := passwordCodec([]byte(password), header[len(backupMagic):])
	if err != nil {
		return err
	}
	payload, err := encrypted.aead.Open(nil, nil, raw[headerLen:], header)
	if err != nil {
		return errors.New("备份密码错误或备份已损坏")
	}
	var backup workspaceBackup
	if err := json.Unmarshal(payload, &backup); err != nil {
		return fmt.Errorf("读取工作区备份: %w", err)
	}
	if backup.Workspace.Version != 1 {
		return errors.New("不支持此备份的工作区版本")
	}
	return s.restoreBackup(backup)
}

func (s *Store) restoreBackup(backup workspaceBackup) error {
	if len(backup.Session) > maxSessionSize {
		return errors.New("备份中的会话数据过大")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := backup.Workspace
	history := next.History
	next.History = nil
	normalize(&next)
	if next.Settings.TimeoutSec > 3600 {
		next.Settings.TimeoutSec = 3600
	}
	if next.Settings.MaxHistory < 20 {
		next.Settings.MaxHistory = 200
	}
	if next.Settings.MaxHistory > 2000 {
		next.Settings.MaxHistory = 2000
	}
	pruneRecent(&next)
	var index historyIndex
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if err := pruneHistory(tx, 0); err != nil {
			return err
		}
		for i := min(len(history), next.Settings.MaxHistory) - 1; i >= 0; i-- {
			sequence, err := s.insertHistory(tx, history[i])
			if err != nil {
				return err
			}
			index.push(sequence, summaryFor(history[i]))
		}
		if err := s.replaceSession(tx, backup.Session); err != nil {
			return err
		}
		if err := s.put(tx, configBucket, cookieKey, backup.Cookies); err != nil {
			return err
		}
		return s.writeEntities(tx, s.data, next)
	}); err != nil {
		return err
	}
	s.data = next
	s.history = index
	return nil
}
