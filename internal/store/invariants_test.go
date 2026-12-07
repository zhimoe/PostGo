package store

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

func TestPassphraseStoreRejectsWrongPassword(t *testing.T) {
	dir := t.TempDir()
	const password = "a-long-test-secret"
	st, err := OpenWithPassphrase(dir, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(w *model.Workspace) error {
		w.Collections[0].Name = "retained"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if wrong, err := OpenWithPassphrase(dir, []byte("a-different-password")); err == nil {
		wrong.Close()
		t.Fatal("wrong password was accepted")
	}
	st, err = OpenWithPassphrase(dir, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if st.Configuration().Collections[0].Name != "retained" {
		t.Fatal("failed unlock changed stored data")
	}
}

func TestAtomicStreamRetainsDestinationOnReadFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "download.bin")
	const old = "old file"
	if err := WriteAtomic(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("early disconnect")
	src := io.MultiReader(strings.NewReader("unfinished"), failingReader{failure})
	if _, err := WriteAtomicFrom(path, src, 0o600); !errors.Is(err, failure) {
		t.Fatalf("stream error = %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != old {
		t.Fatalf("destination after partial read = %q, err = %v", raw, err)
	}
}

type failingReader struct{ failure error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.failure }

func TestExportsCannotOverwriteWorkspaceStorage(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, name := range []string{databaseFile, "key-id", passphraseSaltFile, "postgo.log"} {
		if err := st.CheckExportPath(filepath.Join(dir, name)); err == nil {
			t.Errorf("workspace file allowed as export target: %s", name)
		}
	}
	if err := st.CheckExportPath(filepath.Join(dir, "backup.postgo-backup")); err != nil {
		t.Fatalf("ordinary export target rejected: %v", err)
	}
}

func TestEncryptedBackupRestoresAcrossWorkspaceKeys(t *testing.T) {
	srcCodec, err := newCodec(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	dstCodec, err := newCodec(bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	src, err := open(t.TempDir(), srcCodec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.Close() })
	destination := t.TempDir()
	dst, err := open(destination, dstCodec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dst.Close() })
	const secret = "portable-workspace-test-credential"
	if err := src.Update(func(w *model.Workspace) error {
		w.Globals = []model.KV{{Key: "token", Value: secret, Enabled: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := src.UpdateSession(SessionDelta{
		Layout: `{"activeTabId":"one"}`, Order: []string{"one"},
		Changed: map[string]string{"one": `{"id":"one","dirty":true}`},
	}); err != nil {
		t.Fatal(err)
	}
	cookies := []model.StoredCookie{{Host: "example.test", Domain: "example.test", Name: "session", Path: "/", Value: secret}}
	if err := src.SaveCookies(cookies); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"earlier", "latest"} {
		if err := src.AddHistory(model.HistoryEntry{ID: id, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "workspace.postgo-backup")
	const password = "testing-only-passphrase"
	if err := src.ExportBackup(path, password); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(secret)) {
		t.Fatalf("backup bytes exposed a credential, error = %v", err)
	}
	before := dst.Configuration()
	if err := dst.RestoreBackup(path, "a wrong password"); err == nil || !reflect.DeepEqual(dst.Configuration(), before) {
		t.Fatalf("wrong password changed workspace: %v", err)
	}
	damaged := slices.Clone(raw)
	damaged[len(damaged)-1] ^= 1
	if err := os.WriteFile(path+".damaged", damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dst.RestoreBackup(path+".damaged", password); err == nil || !reflect.DeepEqual(dst.Configuration(), before) {
		t.Fatalf("tampering changed workspace: %v", err)
	}
	if err := dst.RestoreBackup(path, password); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	dst, err = open(destination, dstCodec)
	if err != nil {
		t.Fatal(err)
	}
	workspace := dst.Configuration()
	history, _, err := dst.HistoryPage(0, workspace.Settings.MaxHistory, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].ID != "latest" || workspace.Globals[0].Value != secret {
		t.Fatalf("restored workspace = %+v history = %+v", workspace, history)
	}
	sourceSession, _ := src.LoadSession()
	if session, err := dst.LoadSession(); err != nil || !bytes.Equal(sourceSession, session) {
		t.Fatalf("restored session = %s, error = %v", session, err)
	}
	if got, err := dst.LoadCookies(); err != nil || !reflect.DeepEqual(got, cookies) {
		t.Fatalf("restored cookies = %+v, error = %v", got, err)
	}
}

func TestBlobMigrationAndScopedWrites(t *testing.T) {
	dir := t.TempDir()
	db, err := bolt.Open(filepath.Join(dir, databaseFile), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	old := seedWorkspace()
	old.Collections = append(old.Collections, model.Collection{ID: "other", Name: "Other"})
	// Some legacy records can share an ID. They must survive migration.
	old.Collections = append(old.Collections, model.Collection{ID: "other", Name: "Duplicate"})
	encrypted, err := newCodec(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	holder := &Store{codec: encrypted}
	if err := db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucket(configBucket); err != nil {
			return err
		}
		return holder.put(tx, configBucket, workspaceKey, old)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := open(dir, encrypted)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	key := []byte(entityKeys(old.Collections, func(c model.Collection) string { return c.ID })[1])
	readRow := func() []byte {
		var result []byte
		if err := st.db.View(func(tx *bolt.Tx) error {
			if tx.Bucket(configBucket).Get(workspaceKey) != nil {
				t.Fatal("legacy workspace blob still present")
			}
			result = bytes.Clone(tx.Bucket(collectionsBucket).Get(key))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := readRow()
	if err := st.EditCollections(func(w *model.Workspace) error {
		w.Collections[0].Items[0].Name = "changed"
		return nil
	}, "col_demo"); err != nil {
		t.Fatal(err)
	}
	after := readRow()
	if len(before) == 0 || !bytes.Equal(before, after) {
		t.Fatal("unrelated encrypted collection was rewritten")
	}
	if cfg := st.Configuration(); cfg.Collections[0].Items[0].Name != "changed" || cfg.Collections[2].Name != "Duplicate" {
		t.Fatalf("workspace = %+v", cfg.Collections)
	}
}

func FuzzSessionTransactions(f *testing.F) {
	f.Add("first", "second", false)
	f.Add("中文", "different", true)
	f.Fuzz(func(t *testing.T, a, b string, invalid bool) {
		if len(a)+len(b) > 100_000 {
			t.Skip()
		}
		st, err := Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		tab := func(id, value string) string {
			raw, err := json.Marshal(map[string]string{"id": id, "body": value})
			if err != nil {
				t.Skip()
			}
			return string(raw)
		}
		initial := SessionDelta{Layout: `{"version":1}`, Order: []string{"a", "b"},
			Changed: map[string]string{"a": tab("a", a), "b": tab("b", b)}}
		if err := st.UpdateSession(initial); err != nil {
			t.Fatal(err)
		}
		before, err := st.LoadSession()
		if err != nil {
			t.Fatal(err)
		}
		next := SessionDelta{Layout: `{"version":1}`, Order: []string{"b", "a"}, Changed: map[string]string{"b": tab("b", a)}}
		if invalid {
			next.Order[1] = "missing"
		}
		updateErr := st.UpdateSession(next)
		after, err := st.LoadSession()
		if err != nil {
			t.Fatal(err)
		}
		if invalid {
			if updateErr == nil || !bytes.Equal(before, after) {
				t.Fatalf("rejected delta changed session: %s, %s, %v", before, after, updateErr)
			}
			return
		}
		var decoded struct {
			Tabs []map[string]string `json:"tabs"`
		}
		if updateErr != nil || json.Unmarshal(after, &decoded) != nil ||
			len(decoded.Tabs) != 2 || decoded.Tabs[0]["id"] != "b" ||
			decoded.Tabs[1]["id"] != "a" || decoded.Tabs[0]["body"] != a || decoded.Tabs[1]["body"] != a {
			t.Fatalf("delta reordered or changed wrong records: %s, %v", after, updateErr)
		}
	})
}

func FuzzRequestScopeIsolation(f *testing.F) {
	f.Add("workspace value", "new value", false)
	f.Add("环境", "", true)
	f.Fuzz(func(t *testing.T, before, after string, exact bool) {
		ws := seedWorkspace()
		ws.Globals = []model.KV{{Key: "global", Value: before}}
		st := &Store{data: ws}
		scope := st.RequestScope("", "col_demo", exact)
		if exact != (scope.EnvironmentID == "" && scope.EnvironmentVars == nil) {
			t.Fatalf("unexpected environment for exact=%t: %+v", exact, scope)
		}
		scope.Globals[0].Value = after
		if got := st.RequestScope("", "", exact).Globals[0].Value; got != before {
			t.Fatalf("caller changed persistent globals: %q", got)
		}
	})
}

func FuzzHistoryIndexTransitions(f *testing.F) {
	f.Add([]byte{0, 1, 5, 2, 10, 3, 9, 13})
	f.Add([]byte{0, 0, 0, 3, 3, 4, 4, 0, 4, 0})
	f.Fuzz(func(t *testing.T, operations []byte) {
		if len(operations) > 80 {
			t.Skip()
		}
		st, err := Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		st.db.NoSync = true
		var expected []model.HistoryEntry
		limit := st.Settings().MaxHistory
		for i, op := range operations {
			id := fmt.Sprint(op >> 4)
			switch op % 8 {
			case 0, 1, 2, 4, 5:
				entry := model.HistoryEntry{ID: id,
					Request: model.Request{Name: fmt.Sprintf("record-%d-%d", i, op%3)}}
				if err := st.AddHistory(entry); err != nil {
					t.Fatal(err)
				}
				expected = append([]model.HistoryEntry{entry}, expected...)
			case 3:
				index := slices.IndexFunc(expected, func(e model.HistoryEntry) bool { return e.ID == id })
				err := st.DeleteHistory(id)
				if (err == nil) != (index >= 0) {
					t.Fatalf("delete %q: %v", id, err)
				}
				if index >= 0 {
					expected = slices.Delete(expected, index, index+1)
				}
			case 6:
				if err := st.ClearHistory(); err != nil {
					t.Fatal(err)
				}
				expected = nil
			case 7:
				limit = 1 + int(op>>4)
				if err := st.Update(func(w *model.Workspace) error {
					w.Settings.MaxHistory = limit
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			expected = expected[:min(len(expected), limit)]
			match := slices.IndexFunc(expected, func(e model.HistoryEntry) bool { return e.ID == id })
			if got, err := st.HistoryEntry(id); (err == nil) != (match >= 0) ||
				match >= 0 && got.Request.Name != expected[match].Request.Name {
				t.Fatalf("latest history %q = %+v, %v", id, got, err)
			}
			offset, pageSize := int(op>>5), 4
			search := []string{"", "-1", "record-", "record-1", "other"}[int(op/2)%5]
			matches := make([]string, 0)
			for _, entry := range expected {
				if strings.Contains(entry.Request.Name, search) {
					matches = append(matches, entry.Request.Name)
				}
			}
			start := min(offset, len(matches))
			got, total, err := st.HistoryPage(offset, pageSize, search, i%2 == 0)
			page := matches[start:min(start+pageSize, len(matches))]
			if err != nil || total != len(matches) || len(got) != len(page) {
				t.Fatalf("page length/total mismatch: %v (%d) want %v (%d): %v", got, total, page, len(matches), err)
			}
			for i, name := range page {
				if got[i].Request.Name != name {
					t.Fatalf("page index %d = %s, expected %s", i, got[i].Request.Name, name)
				}
			}
		}
	})
}

func TestHistorySearchIncludesUnindexedLongEntry(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i, name := range []string{"old MATCH 内容", "other", strings.Repeat("x", 4200) + " MATCH 内容"} {
		if err := st.AddHistory(model.HistoryEntry{ID: fmt.Sprint(i), Request: model.Request{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"2", "0"}
	for _, search := range []string{"match 内容", "内容", "MA"} {
		entries, total, err := st.HistoryPage(0, 10, search, true)
		if err != nil || total != len(want) || len(entries) != len(want) {
			t.Fatalf("long-record search %q returned %d/%d: %v", search, len(entries), total, err)
		}
		for i, id := range want {
			if entries[i].ID != id {
				t.Fatal("search changed newest-first order")
			}
		}
	}
}

func FuzzCheckExportPathRejectsWorkspaceFiles(f *testing.F) {
	f.Add("postgo.db", true)
	f.Add("key-salt", true)
	f.Add("postgo.log.1", true)
	f.Add("POSTGO.DB", false)
	f.Add("export.json", false)
	f.Fuzz(func(t *testing.T, name string, dangling bool) {
		if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
			return
		}
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		reserved := []string{databaseFile, workspaceFile, sessionFile, "key-id", passphraseSaltFile, "postgo.log", "postgo.log.1"}
		isReserved := slices.ContainsFunc(reserved, func(r string) bool { return strings.EqualFold(r, name) })
		direct := filepath.Join(dir, name)
		if err := st.CheckExportPath(direct); (err != nil) != isReserved {
			t.Fatalf("CheckExportPath(%q) err=%v, wantReserved=%v", name, err, isReserved)
		}
		if dangling {
			outside := t.TempDir()
			link := filepath.Join(outside, "link.out")
			if err := os.Symlink(direct, link); err == nil {
				if err := st.CheckExportPath(link); (err != nil) != isReserved {
					t.Fatalf("dangling symlink to %q err=%v, wantReserved=%v", name, err, isReserved)
				}
			}
		}
	})
}

func FuzzUpdateMetaPreservesEntities(f *testing.F) {
	f.Add("dark", 50, "https://proxy.example:8080")
	f.Add("light", 200, "")
	f.Fuzz(func(t *testing.T, theme string, maxHistory int, proxy string) {
		dir := t.TempDir()
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		st, err = Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		beforeCols := st.Collections()
		beforeEnvs := st.EnvironmentData().Environments
		if err := st.UpdateMeta(func(w *model.Workspace) error {
			w.Settings.Theme = theme
			w.Settings.MaxHistory = maxHistory
			w.Settings.ProxyURL = proxy
			w.Globals = []model.KV{{ID: "g1", Key: "k", Value: proxy, Enabled: true}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(st.Collections(), beforeCols) || !reflect.DeepEqual(st.EnvironmentData().Environments, beforeEnvs) {
			t.Fatal("UpdateMeta mutated collections or environments")
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		if !reflect.DeepEqual(reopened.Collections(), beforeCols) || !reflect.DeepEqual(reopened.EnvironmentData().Environments, beforeEnvs) {
			t.Fatal("reopened entities diverged after UpdateMeta")
		}
		if reopened.Settings().ProxyURL != proxy {
			t.Fatalf("reopened proxy = %q, want %q", reopened.Settings().ProxyURL, proxy)
		}
	})
}

func TestRestoreBackupClampsBoundsAndRejectsOversizedSession(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	before := st.Configuration()
	oversized := workspaceBackup{
		Workspace: model.Workspace{Version: 1},
		Session:   bytes.Repeat([]byte("a"), maxSessionSize+1),
	}
	if err := st.restoreBackup(oversized); err == nil {
		t.Fatal("expected oversized session in backup to fail")
	}
	if !reflect.DeepEqual(st.Configuration(), before) {
		t.Fatal("failed restore altered configuration")
	}
	unclamped := workspaceBackup{
		Workspace: model.Workspace{
			Version:    1,
			Settings:   model.Settings{TimeoutSec: 99999, MaxHistory: 99999, Theme: "invalid"},
			RecentHTTP: []string{filepath.Join(t.TempDir(), "missing.http")},
		},
	}
	if err := st.restoreBackup(unclamped); err != nil {
		t.Fatal(err)
	}
	got := st.Configuration()
	if got.Settings.TimeoutSec != 3600 || got.Settings.MaxHistory != 2000 || got.Settings.Theme != "system" || len(got.RecentHTTP) != 0 {
		t.Fatalf("unclamped restore = %+v", got.Settings)
	}
}
