package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mark-it-down/mark-it-down/internal/library"
)

func docFolder(t *testing.T, lib *library.Library, id string) string {
	t.Helper()
	folder, err := library.ResolveExisting(lib.Root, id)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func historyEntries(t *testing.T, srv *httptest.Server, id string) int {
	t.Helper()
	code, out := getAs(t, srv.URL+"/api/documents/"+id+"/history", "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("history: %d", code)
	}
	if h, ok := out["history"].([]any); ok {
		return len(h)
	}
	return -1
}

// GET on a document with corrupt meta.json must return 500 (not panic).
func TestGetDocumentCorruptMeta(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "corrupt-get")
	metaPath := filepath.Join(docFolder(t, lib, "corrupt-get"), "meta.json")
	os.WriteFile(metaPath, []byte("{not json"), 0o644)

	code, out := getAs(t, srv.URL+"/api/documents/corrupt-get", "editor.alice")
	if code != http.StatusInternalServerError {
		t.Fatalf("corrupt meta GET: code=%d out=%v, want 500", code, out)
	}
}

// GET on a document with a missing meta.json must return 500.
func TestGetDocumentMissingMeta(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "nometa-get")
	os.Remove(filepath.Join(docFolder(t, lib, "nometa-get"), "meta.json"))

	code, _ := getAs(t, srv.URL+"/api/documents/nometa-get", "editor.alice")
	if code != http.StatusInternalServerError {
		t.Fatalf("missing meta GET: code=%d, want 500", code)
	}
}

// A document whose tags violate the pre-approved policy must still render on
// the read path (tolerant load) — a policy change must not brick documents.
func TestGetDocumentTolerantOfPolicyViolations(t *testing.T) {
	srv, lib, _ := newTestServerWithPolicy(t, "pre-approved", []string{"ok"})
	id, err := lib.Create("stale-tags", "# legacy content")
	if err != nil {
		t.Fatal(err)
	}
	// Write a sidecar carrying a now-disallowed tag directly to disk.
	meta := `{"id":"stale-tags","title":"Legacy","tags":["legacy"],"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}`
	os.WriteFile(filepath.Join(docFolder(t, lib, id), "meta.json"), []byte(meta), 0o644)

	code, out := getAs(t, srv.URL+"/api/documents/"+id, "viewer.bob")
	if code != http.StatusOK {
		t.Fatalf("stale-tag doc GET: code=%d out=%v, want 200", code, out)
	}
	if out["body"] != "# legacy content" {
		t.Fatalf("body = %v", out["body"])
	}
}

// PUT commit with corrupt meta must 500 WITHOUT changing current.md or
// appending a history entry.
func TestCommitCorruptMetaNoWrite(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "corrupt-put")
	folder := docFolder(t, lib, "corrupt-put")
	os.WriteFile(filepath.Join(folder, "meta.json"), []byte("garbage"), 0o644)

	code, out := putAs(t, srv.URL+"/api/documents/corrupt-put", `{"content":"# changed"}`, "editor.alice")
	if code != http.StatusInternalServerError {
		t.Fatalf("corrupt meta PUT: code=%d out=%v, want 500", code, out)
	}
	// current.md unchanged
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "x" {
		t.Fatalf("current.md was overwritten despite 500: %q", body)
	}
	// no history entry was added
	if after := historyEntries(t, srv, "corrupt-put"); after != 0 {
		t.Fatalf("history grew despite 500: %d entries", after)
	}
}

// A commit whose tags fail validation must be rejected BEFORE any write:
// current.md and history must be untouched (M2 ordering fix).
func TestCommitValidationRejectsBeforeWrite(t *testing.T) {
	srv, lib, _ := newTestServerWithPolicy(t, "pre-approved", []string{"ok"})
	seedDoc(t, srv, "order-doc")
	folder := docFolder(t, lib, "order-doc")

	code, out := putAs(t, srv.URL+"/api/documents/order-doc", `{"content":"# new","tags":["not-approved"]}`, "editor.alice")
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("disallowed tags commit: code=%d out=%v, want 422", code, out)
	}
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "x" {
		t.Fatalf("current.md written despite 422: %q", body)
	}
	if after := historyEntries(t, srv, "order-doc"); after != 0 {
		t.Fatalf("history entry written despite 422: %d entries", after)
	}
	// A valid commit still works afterwards.
	if code, out := putAs(t, srv.URL+"/api/documents/order-doc", `{"content":"# ok","tags":["ok"],"comment":"valid"}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("valid commit after reject: %d %v", code, out)
	}
}

// PATCH on a document with corrupt meta must 500 (not clobber meta.json).
func TestPatchCorruptMeta(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "corrupt-patch")
	metaPath := filepath.Join(docFolder(t, lib, "corrupt-patch"), "meta.json")
	os.WriteFile(metaPath, []byte("{{{"), 0o644)

	code, out := rawCall(t, http.MethodPatch, srv.URL+"/api/documents/corrupt-patch", "editor.alice", "application/json", `{"title":"X"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("corrupt meta PATCH: code=%d out=%v, want 500", code, out)
	}
	// corrupt file must not have been overwritten with an empty sidecar
	data, _ := os.ReadFile(metaPath)
	if string(data) != "{{{" {
		t.Fatalf("meta.json clobbered by failed PATCH: %q", data)
	}
}
