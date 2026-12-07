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
