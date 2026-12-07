package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
)

const maxAppLogSize = 1 << 20

type appLog struct {
	mu   sync.Mutex
	path string
	file *os.File
	size int64
}

func openAppLog(dir string) (*appLog, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	out := &appLog{path: filepath.Join(dir, "postgo.log")}
	if err := out.open(); err != nil {
		return nil, err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, out))
	return out, nil
}

func (out *appLog) open() error {
	// A symlink could make the application append to an unrelated user file.
	if info, err := os.Lstat(out.path); err == nil && !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	file, err := os.OpenFile(out.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	out.file, out.size = file, info.Size()
	return nil
}

func (out *appLog) Write(entry []byte) (int, error) {
	out.mu.Lock()
	defer out.mu.Unlock()
	if out.file == nil {
		if err := out.open(); err != nil {
			return 0, err
		}
	}
	if out.size > 0 && out.size+int64(len(entry)) > maxAppLogSize {
		_ = out.file.Close()
		out.file = nil
		_ = os.Remove(out.path + ".1")
		if err := os.Rename(out.path, out.path+".1"); err != nil {
			return 0, err
		}
		if err := out.open(); err != nil {
			return 0, err
		}
	}
	n, err := out.file.Write(entry)
	out.size += int64(n)
	return n, err
}

func (out *appLog) Close() {
	log.SetOutput(os.Stderr)
	out.mu.Lock()
	defer out.mu.Unlock()
	if out.file != nil {
		_ = out.file.Close()
		out.file = nil
	}
}
