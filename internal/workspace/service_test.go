package workspace

import (
	"reflect"
	"testing"

	"postgo/internal/model"
	"postgo/internal/store"
)

func FuzzDuplicateIsolatesTreeAndRequestRows(f *testing.F) {
	f.Add(uint8(1))
	f.Add(uint8(6))
	f.Fuzz(func(t *testing.T, depth uint8) {
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		service := New(st)
		collection, err := service.CreateCollection("copy property")
		if err != nil {
			t.Fatal(err)
		}
		var root, parent string
		for i := range 1 + depth%7 {
			folder, err := service.CreateFolder(collection.ID, parent, "folder")
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				root = folder.ID
			}
			parent = folder.ID
		}
		_, err = service.CreateRequest(collection.ID, parent, model.Request{
			Name: "original request", URL: "https://example.test", Headers: []model.KV{{Key: "Accept", ID: "original-header", Enabled: true}},
			Body: model.Body{Type: "urlencoded", URLEncoded: []model.KV{{Key: "fixture", ID: "original-field", Enabled: true}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		before := st.Configuration()
		original := store.FindItem(store.FindCollection(&before, collection.ID).Items, root)
		copied, err := service.DuplicateItem(collection.ID, root)
		if err != nil {
			t.Fatal(err)
		}
		after := st.Configuration()
		found := store.FindItem(store.FindCollection(&after, collection.ID).Items, root)
		if !reflect.DeepEqual(original, found) {
			t.Fatal("duplicating a subtree changed the original")
		}
		duplicate := &copied
		for len(original.Items) > 0 {
			if original.ID == duplicate.ID || len(duplicate.Items) != len(original.Items) {
				t.Fatalf("copied folder reused identity or lost a child")
			}
			original, duplicate = &original.Items[0], &duplicate.Items[0]
		}
		if original.ID == duplicate.ID || original.Request.ID == duplicate.Request.ID ||
			original.Request.Headers[0].ID == duplicate.Request.Headers[0].ID ||
			original.Request.Body.URLEncoded[0].ID == duplicate.Request.Body.URLEncoded[0].ID {
			t.Fatal("duplicate reused a request or row ID")
		}
	})
}

func FuzzMoveItemPreservesTreeAndAcyclicity(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{5, 0, 1, 2, 10, 11})
	f.Fuzz(func(t *testing.T, ops []byte) {
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		svc := New(st)
		colA, _ := svc.CreateCollection("A")
		colB, _ := svc.CreateCollection("B")
		f1, _ := svc.CreateFolder(colA.ID, "", "F1")
		f2, _ := svc.CreateFolder(colA.ID, f1.ID, "F2")
		r1, _ := svc.CreateRequest(colA.ID, f2.ID, model.Request{Name: "R1", Method: "GET", URL: "https://a.test"})
		fB, _ := svc.CreateFolder(colB.ID, "", "FB")
		// Also test cross-collection move when destination folder shares an ID with a descendant.
		if err := st.Update(func(w *model.Workspace) error {
			dst := store.FindCollection(w, colB.ID)
			dst.Items = append(dst.Items, model.Item{ID: f2.ID, Kind: "folder", Name: "SharedID", Items: []model.Item{}})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var countItems func([]model.Item) int
		countItems = func(items []model.Item) int {
			n := len(items)
			for _, it := range items {
				n += countItems(it.Items)
			}
			return n
		}
		totalItems := func() int {
			total := 0
			for _, c := range svc.Collections() {
				if c.ID == colA.ID || c.ID == colB.ID {
					total += countItems(c.Items)
				}
			}
			return total
		}
		initial := totalItems()
		colIDs := []string{colA.ID, colB.ID}
		itemIDs := []string{f1.ID, f2.ID, r1.ItemID, fB.ID}
		parentIDs := []string{"", f1.ID, f2.ID, fB.ID}
		for _, op := range ops[:min(len(ops), 24)] {
			srcCol := colIDs[int(op)&1]
			dstCol := colIDs[(int(op)>>1)&1]
			itemID := itemIDs[(int(op)>>2)&3]
			parentID := parentIDs[(int(op)>>4)&3]
			idx := int(op>>6) - 1
			_ = svc.MoveItem(srcCol, itemID, dstCol, parentID, idx)
			if got := totalItems(); got != initial {
				t.Fatalf("MoveItem changed total item count: got %d, want %d", got, initial)
			}
		}
	})
}
