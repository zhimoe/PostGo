package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"postgo/internal/model"
)

func TestOpenSeedsAndPersists(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws := st.Configuration()
	if len(ws.Collections) != 1 || len(ws.Environments) != 1 || ws.ActiveEnvironment != "env_demo" {
		t.Fatalf("seed: %+v", ws)
	}
	if _, err := os.Stat(filepath.Join(dir, databaseFile)); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteDemoHTTP(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, examplesDir, demoHTTP)); err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(w *model.Workspace) error {
		w.Collections = append(w.Collections, model.Collection{ID: "col_x", Name: "X", Items: []model.Item{}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddHistory(model.HistoryEntry{ID: "h1", At: time.Now(), Request: model.Request{ID: "r", Method: "GET", URL: "https://example.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRecentHTTP(filepath.Join(dir, examplesDir, demoHTTP)); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSession(SessionDelta{Layout: `{"active":"x"}`, Order: []string{}}); err != nil {
		t.Fatal(err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	ws = again.Configuration()
	history, _, err := again.HistoryPage(0, ws.Settings.MaxHistory, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Collections) != 2 || len(history) != 1 || history[0].ID != "h1" {
		t.Fatalf("reload: %+v history=%+v", ws, history)
	}
	session, err := again.LoadSession()
	if err != nil || string(session) != `{"active":"x","tabs":[]}` {
		t.Fatalf("session: %q %v", session, err)
	}
}

func TestHistoryLimit(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Update(func(w *model.Workspace) error {
		w.Settings.MaxHistory = 20
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if err := st.AddHistory(model.HistoryEntry{ID: "h"}); err != nil {
			t.Fatal(err)
		}
	}
	if entries, total, err := st.HistoryPage(0, 100, "", true); err != nil || len(entries) != 20 || total != 20 {
		t.Fatalf("history: len=%d total=%d err=%v", len(entries), total, err)
	}
}

func TestCorruptWorkspaceRecovers(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, workspaceFile), []byte("{ broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if len(st.Configuration().Collections) == 0 {
		t.Fatal("expected seed after corrupt file")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, workspaceFile+".bad-*"))
	if len(matches) != 1 {
		t.Fatalf("bad file copies: %v", matches)
	}
	raw, err := os.ReadFile(matches[0])
	if err != nil || string(raw) != "{ broken" {
		t.Fatalf("bad file: %q %v", raw, err)
	}
}

func TestPruneRecent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.http")
	existing := filepath.Join(dir, "exists.http")
	if err := os.WriteFile(existing, []byte("GET https://example.com"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := seedWorkspace()
	ws.RecentHTTP = []string{missing, existing}
	data, _ := json.Marshal(ws)
	if err := os.WriteFile(filepath.Join(dir, workspaceFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	recent := st.Configuration().RecentHTTP
	if len(recent) != 1 || recent[0] != existing {
		t.Fatalf("recent: %v", recent)
	}
}

func TestFindAndRemove(t *testing.T) {
	ws := seedWorkspace()
	col := FindCollection(&ws, "col_demo")
	if col == nil {
		t.Fatal("collection")
	}
	if item := FindItem(col.Items, "item_demo_headers"); item == nil || item.Request == nil {
		t.Fatalf("nested item: %+v", item)
	}
	removed, ok := RemoveItem(&col.Items, "item_demo_vars")
	if !ok || removed.Kind != "folder" {
		t.Fatalf("remove: %+v %v", removed, ok)
	}
	if FindItem(col.Items, "item_demo_headers") != nil {
		t.Fatal("nested item still present")
	}
}

func TestFailedUpdateLeavesConfigurationIntact(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := st.Configuration().Settings.Theme
	wantErr := errors.New("validation failed")
	err = st.Update(func(w *model.Workspace) error {
		w.Settings.Theme = "dark"
		return wantErr
	})
	if !errors.Is(err, wantErr) || st.Configuration().Settings.Theme != before {
		t.Fatalf("failed validation changed the workspace: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(w *model.Workspace) error {
		w.Settings.Theme = "dark"
		return nil
	})
	if err == nil || st.Configuration().Settings.Theme != before {
		t.Fatalf("failed commit changed the workspace: %v", err)
	}
}

func TestProtectedMigrationAndHistoryPagination(t *testing.T) {
	dir := t.TempDir()
	old := seedWorkspace()
	old.History = []model.HistoryEntry{
		{ID: "latest", Request: model.Request{URL: "https://example.test/?token=sample-credential"}},
		{ID: "older", Request: model.Request{Name: "previous request"}},
	}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, workspaceFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionFile), []byte(`{"draft":"sample-session-secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	codec, err := newCodec(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	st, err := open(dir, codec)
	if err != nil {
		t.Fatal(err)
	}
	page, count, err := st.HistoryPage(0, 1, "", true)
	if err != nil || count != 2 || len(page) != 1 || page[0].ID != "latest" || strings.Contains(page[0].Request.URL, "sample-credential") {
		t.Fatalf("page: %#v, count %d, error %v", page, count, err)
	}
	page, count, err = st.HistoryPage(0, 1, "previous", true)
	if err != nil || count != 1 || len(page) != 1 || page[0].ID != "older" {
		t.Fatalf("filtered page: %#v, count %d, error %v", page, count, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{workspaceFile, sessionFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy file still exists: %s: %v", name, err)
		}
	}
	raw, err = os.ReadFile(filepath.Join(dir, databaseFile))
	if err != nil || bytes.Contains(raw, []byte("sample-session-secret")) {
		t.Fatalf("database was readable in plaintext: %v", err)
	}
	st, err = open(dir, codec)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	session, err := st.LoadSession()
	if err != nil || !bytes.Contains(session, []byte("sample-session-secret")) {
		t.Fatalf("session did not survive migration: %v", err)
	}
}
