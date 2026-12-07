package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
)

const backupExtension = ".postgo-backup"

var backupFilters = []mygo.FileFilter{{Name: "PostGo 工作区备份", Extensions: []string{"postgo-backup"}}}

func (a *API) ExportWorkspaceBackup(ctx context.Context, password string) (bool, error) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent: mygo.CallerWindow(ctx), Title: "导出工作区备份",
		DefaultPath: "workspace" + backupExtension, Filters: backupFilters,
	})
	if err != nil || path == "" {
		return false, err
	}
	if !strings.HasSuffix(strings.ToLower(path), backupExtension) {
		path += backupExtension
	}
	err = a.store.ExportBackup(path, password)
	return err == nil, err
}

func (a *API) RestoreWorkspaceBackup(ctx context.Context, password string) (bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx), Title: "选择工作区备份", Filters: backupFilters,
	})
	if err != nil || len(paths) == 0 {
		return false, err
	}
	a.workspaceMu.Lock()
	defer a.workspaceMu.Unlock()
	if err := a.store.RestoreBackup(paths[0], password); err != nil {
		return false, err
	}
	cookies, err := a.store.LoadCookies()
	if err != nil {
		return false, err
	}
	a.workspaceGen.Add(1)
	a.jar.Replace(cookies)
	a.clearRuns()
	applyTheme(a.store.Settings().Theme)
	return true, nil
}
