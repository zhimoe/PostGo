package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"postgo/internal/httpfile"
	"postgo/internal/model"
	"postgo/internal/store"
)

const maxTextFile = 64 << 20

// DownloadResponse streams a request's complete response body to a chosen file.
func (a *API) DownloadResponse(ctx context.Context, request model.Request, options model.SendOptions) (model.Response, error) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent: mygo.CallerWindow(ctx), Title: "发送并保存响应",
		DefaultPath: "response.bin",
	})
	if err != nil || path == "" {
		return model.Response{}, err
	}
	if err := a.store.CheckExportPath(path); err != nil {
		return model.Response{}, err
	}
	response, err := a.send(ctx, request, options, func(body io.Reader) (int64, error) {
		return store.WriteAtomicFrom(path, body, 0o600)
	})
	if err == nil {
		response.SavedTo = path
	}
	return response, err
}

// OpenFile asks for a text file and returns its contents.
func (a *API) OpenFile(ctx context.Context, kind string) (model.OpenedFile, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:  mygo.CallerWindow(ctx),
		Title:   dialogTitle(kind),
		Filters: filtersFor(kind),
	})
	if err != nil {
		return model.OpenedFile{}, err
	}
	if len(paths) == 0 {
		return model.OpenedFile{}, nil
	}
	path := paths[0]
	data, err := readTextFile(path)
	if err != nil {
		return model.OpenedFile{}, err
	}
	return model.OpenedFile{Path: path, Name: filepath.Base(path), Content: string(data)}, nil
}

// OpenHTTPFile asks for an .http file and parses it.
func (a *API) OpenHTTPFile(ctx context.Context) (model.HTTPFile, error) {
	opened, err := a.OpenFile(ctx, "http")
	if err != nil || opened.Path == "" {
		return model.HTTPFile{}, err
	}
	return a.ReadHTTPFile(opened.Path)
}

// ReadHTTPFile reads and parses an .http file.
func (a *API) ReadHTTPFile(path string) (model.HTTPFile, error) {
	data, err := readTextFile(path)
	if err != nil {
		return model.HTTPFile{}, err
	}
	file := httpfile.Parse(string(data), path)
	file.DiskRevision = fileRevision(data)
	if err := a.store.AddRecentHTTP(path); err != nil {
		log.Printf("recent http: %v", err)
	}
	return file, nil
}

func readTextFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("只能打开普通文件")
	}
	if info.Size() > maxTextFile {
		return nil, errors.New("文件超过 64 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTextFile+1))
	if len(data) > maxTextFile {
		return nil, errors.New("文件超过 64 MiB")
	}
	return data, err
}

// ParseHTTPText parses editor contents without touching disk. It is called
// while the user types.
func (a *API) ParseHTTPText(content, path string) model.HTTPFile {
	return httpfile.Parse(content, path)
}

// NewHTTPFile returns a starter .http document.
func (a *API) NewHTTPFile() model.HTTPFile {
	content := strings.Join([]string{
		"@baseUrl = https://httpbin.org",
		"",
		"### 新请求",
		"GET {{baseUrl}}/get",
		"Accept: application/json",
		"",
	}, "\n")
	return httpfile.Parse(content, "")
}

// SaveHTTPFile writes an .http file, asking where when path is empty.
func (a *API) SaveHTTPFile(ctx context.Context, path, content, expectedRevision string) (model.HTTPFile, error) {
	if path == "" {
		chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      mygo.CallerWindow(ctx),
			Title:       "保存 HTTP 文件",
			DefaultPath: "untitled.http",
			Filters:     filtersFor("http"),
		})
		if err != nil {
			return model.HTTPFile{}, err
		}
		if chosen == "" {
			return model.HTTPFile{}, nil
		}
		if filepath.Ext(chosen) == "" {
			chosen += ".http"
		}
		path = chosen
	}
	a.filesMu.Lock()
	defer a.filesMu.Unlock()
	if err := a.store.CheckExportPath(path); err != nil {
		return model.HTTPFile{}, err
	}
	if err := writeHTTPDocument(path, []byte(content), expectedRevision); err != nil {
		return model.HTTPFile{}, err
	}
	if err := a.store.AddRecentHTTP(path); err != nil {
		log.Printf("recent http: %v", err)
	}
	file := httpfile.Parse(content, path)
	file.DiskRevision = fileRevision([]byte(content))
	return file, nil
}

func fileRevision(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func writeHTTPDocument(path string, content []byte, expected string) error {
	mode := os.FileMode(0o600)
	info, err := os.Stat(path)
	switch {
	case err == nil:
		if !info.Mode().IsRegular() {
			return errors.New("只能保存到普通文件")
		}
		if expected != "" {
			if info.Size() > maxTextFile {
				return errors.New("磁盘文件已在其他程序中修改，请重新加载或另存为")
			}
			current, err := readTextFile(path)
			if err != nil {
				return err
			}
			if fileRevision(current) != expected {
				return errors.New("磁盘文件已在其他程序中修改，请重新加载或另存为")
			}
		}
		mode = info.Mode().Perm()
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
	case errors.Is(err, os.ErrNotExist):
		if expected != "" {
			return errors.New("磁盘文件已被移动或删除，请另存为")
		}
	default:
		return err
	}
	return store.WriteAtomic(path, content, mode)
}

// SaveTextFile asks where to save text and writes it.
func (a *API) SaveTextFile(ctx context.Context, defaultName, content string) (string, error) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "保存文件",
		DefaultPath: defaultName,
		Filters:     filtersFor("text"),
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if filepath.Ext(path) == "" && filepath.Ext(defaultName) != "" {
		path += filepath.Ext(defaultName)
	}
	if err := a.store.CheckExportPath(path); err != nil {
		return "", err
	}
	if err := store.WriteAtomic(path, []byte(content), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// SaveBytesFile decodes base64 data and saves it.
func (a *API) SaveBytesFile(ctx context.Context, defaultName, dataBase64 string) (string, error) {
	if dataBase64 == "" {
		return "", errors.New("没有可保存的二进制响应正文")
	}
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "保存响应",
		DefaultPath: defaultName,
		Filters:     filtersFor("text"),
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if filepath.Ext(path) == "" && filepath.Ext(defaultName) != "" {
		path += filepath.Ext(defaultName)
	}
	if err := a.store.CheckExportPath(path); err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", errors.New("响应数据无效")
	}
	if err := store.WriteAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// PickFile asks for a file, for form-data and binary bodies.
func (a *API) PickFile(ctx context.Context, title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:  mygo.CallerWindow(ctx),
		Title:   title,
		Filters: filtersFor("any"),
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	return paths[0], nil
}

// RemoveHTTPRecent forgets an .http file.
func (a *API) RemoveHTTPRecent(path string) error {
	return a.store.RemoveRecentHTTP(path)
}

func dialogTitle(kind string) string {
	switch kind {
	case "http":
		return "打开 HTTP 文件"
	case "postman":
		return "导入 Postman 文件"
	case "openapi":
		return "选择 OpenAPI 或 Swagger 文件"
	case "har":
		return "选择 HAR 文件"
	case "insomnia":
		return "选择 Insomnia 导出文件"
	}
	return "打开文件"
}

func filtersFor(kind string) []mygo.FileFilter {
	switch kind {
	case "http":
		return []mygo.FileFilter{
			{Name: "HTTP 文件", Extensions: []string{"http", "rest"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		}
	case "postman":
		return []mygo.FileFilter{
			{Name: "Postman JSON", Extensions: []string{"json"}},
			{Name: "所有文件", Extensions: []string{"*"}},
		}
	case "openapi":
		return []mygo.FileFilter{{Name: "OpenAPI YAML / JSON", Extensions: []string{"yaml", "yml", "json"}}}
	case "har":
		return []mygo.FileFilter{{Name: "HAR", Extensions: []string{"har", "json"}}}
	case "insomnia":
		return []mygo.FileFilter{{Name: "Insomnia JSON v4", Extensions: []string{"json"}}}
	}
	return []mygo.FileFilter{{Name: "所有文件", Extensions: []string{"*"}}}
}
