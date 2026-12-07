package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/scrypt"
)

const passphraseSaltFile = "key-salt"

type codec struct {
	aead cipher.AEAD
}

func newCodec(key []byte) (codec, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return codec{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return codec{aead: aead}, err
}

func systemCodec(dir string) (codec, error) {
	const service = "PostGo Workspace"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return codec{}, err
	}
	keyID := filepath.Join(dir, "key-id")
	if _, err := os.Stat(filepath.Join(dir, passphraseSaltFile)); err == nil {
		return codec{}, errors.New("此工作区使用密码文件，请设置 POSTGO_WORKSPACE_PASSWORD_FILE")
	} else if !errors.Is(err, os.ErrNotExist) {
		return codec{}, err
	}
	rawID, err := os.ReadFile(keyID)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(filepath.Join(dir, databaseFile)); !errors.Is(statErr, os.ErrNotExist) {
			return codec{}, errors.New("工作区缺少 key-id 文件，请从同一份备份中恢复")
		}
		id := make([]byte, 16)
		rand.Read(id)
		rawID = []byte(hex.EncodeToString(id))
		err = WriteAtomic(keyID, rawID, 0o600)
	}
	if err != nil {
		return codec{}, err
	}
	id, err := hex.DecodeString(string(rawID))
	if err != nil || len(id) != 16 {
		return codec{}, errors.New("工作区 key-id 文件无效")
	}
	account := string(rawID)
	value, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		if _, statErr := os.Stat(filepath.Join(dir, databaseFile)); !errors.Is(statErr, os.ErrNotExist) {
			return codec{}, errors.New("工作区密钥不可用，请恢复原系统凭据库中的 PostGo Workspace 密钥")
		}
		key := make([]byte, 32)
		rand.Read(key)
		value = base64.StdEncoding.EncodeToString(key)
		clear(key)
		err = keyring.Set(service, account, value)
	}
	if err != nil {
		return codec{}, fmt.Errorf("无法访问系统凭据库，请解锁系统钥匙串或启用桌面 Secret Service：%w", err)
	}
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(key) != 32 {
		return codec{}, errors.New("工作区密钥无效")
	}
	defer clear(key)
	return newCodec(key)
}

func passwordCodec(password, salt []byte) (codec, error) {
	const cost = 1 << 17
	key, err := scrypt.Key(password, salt, cost, 8, 1, 32)
	if err != nil {
		return codec{}, err
	}
	defer clear(key)
	return newCodec(key)
}

func workspacePasswordCodec(dir string, password []byte) (codec, error) {
	if len(password) < 12 {
		return codec{}, errors.New("工作区密码至少需要 12 字节")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return codec{}, err
	}
	if _, err := os.Stat(filepath.Join(dir, "key-id")); err == nil {
		return codec{}, errors.New("此工作区使用系统凭据库。请在新数据目录恢复加密备份")
	} else if !errors.Is(err, os.ErrNotExist) {
		return codec{}, err
	}
	const saltSize = 32
	path := filepath.Join(dir, passphraseSaltFile)
	salt, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(filepath.Join(dir, databaseFile)); !errors.Is(statErr, os.ErrNotExist) {
			return codec{}, errors.New("工作区缺少 key-salt 文件，请恢复原工作区的 salt")
		}
		salt = make([]byte, saltSize)
		rand.Read(salt)
		file, writeErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if writeErr != nil {
			return codec{}, writeErr
		}
		_, writeErr = file.Write(salt)
		if writeErr == nil {
			writeErr = file.Sync()
		}
		if writeErr = errors.Join(writeErr, file.Close()); writeErr != nil {
			_ = os.Remove(path)
			return codec{}, writeErr
		}
	} else if err != nil {
		return codec{}, err
	}
	if len(salt) != saltSize {
		return codec{}, errors.New("工作区 key-salt 文件无效")
	}
	return passwordCodec(password, salt)
}

func (s *Store) put(tx *bolt.Tx, bucket, key []byte, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if s.codec.aead != nil {
		raw = s.codec.aead.Seal(nil, nil, raw, aad(bucket, key))
	}
	return tx.Bucket(bucket).Put(key, raw)
}

func (s *Store) decode(bucket, key, raw []byte, target any) error {
	if s.codec.aead != nil {
		var err error
		raw, err = s.codec.aead.Open(nil, nil, raw, aad(bucket, key))
		if err != nil {
			return fmt.Errorf("无法解密工作区数据：%w", err)
		}
	}
	return json.Unmarshal(raw, target)
}

func aad(bucket, key []byte) []byte {
	out := make([]byte, 0, len(bucket)+1+len(key))
	out = append(out, bucket...)
	out = append(out, 0)
	return append(out, key...)
}
