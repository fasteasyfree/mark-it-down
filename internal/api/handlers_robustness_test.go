package api

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"testing"
)

func TestDateFilterValidation(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "date-doc")
	cases := []struct {
		query string
		want  int
	}{
		{"from=2026-01-01", http.StatusOK},
		{"to=2026-12-31", http.StatusOK},
		{"from=2026-01-01&to=2026-12-31", http.StatusOK},
		{"from=garbage", http.StatusBadRequest},
		{"from=2026-13-01", http.StatusBadRequest},
		{"to=not-a-date-at-all", http.StatusBadRequest},
		{"from=2026-06-01T00:00:00Z", http.StatusBadRequest},
		{"from=2026-06-01&to=2026-05-01", http.StatusBadRequest}, // from after to
	}
	for _, c := range cases {
		code, _ := getAs(t, srv.URL+"/api/documents?"+c.query, "viewer.bob")
		if code != c.want {
			t.Fatalf("list ?%s: code=%d, want %d", c.query, code, c.want)
		}
		code, _ = getAs(t, srv.URL+"/api/search?q=&"+c.query, "viewer.bob")
		if code != c.want {
			t.Fatalf("search ?%s: code=%d, want %d", c.query, code, c.want)
		}
	}
}

// Deleting a document whose meta.json is corrupt must still succeed (the
// move is what matters; the deletedAt stamp is best-effort).
func TestDeleteDocumentWithCorruptMeta(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "del-corrupt")
	folder, err := library.ResolveExisting(lib.Root, "del-corrupt")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(folder, "meta.json"), []byte("}{"), 0o644)

	code, out := rawCall(t, http.MethodDelete, srv.URL+"/api/documents/del-corrupt", "editor.alice", "", "")
	if code != http.StatusOK {
		t.Fatalf("delete with corrupt meta: code=%d out=%v, want 200", code, out)
	}
	// The document is now in the trash on disk (a corrupt sidecar does not
	// block the move; the purge job's mtime fallback covers its age).
	trashFolder, err := library.ResolveTrashExisting(lib.Root, "del-corrupt")
	if err != nil {
		t.Fatalf("document not moved to trash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trashFolder, "current.md")); err != nil {
		t.Fatalf("trashed document incomplete: %v", err)
	}
	// The admin trash view still serves normally.
	if code, _ := getAs(t, srv.URL+"/api/documents?deleted=1", "admin.cara"); code != http.StatusOK {
		t.Fatalf("deleted list: %d", code)
	}
}
