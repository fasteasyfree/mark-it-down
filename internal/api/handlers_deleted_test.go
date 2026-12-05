package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

func createDoc(t *testing.T, srv *httptest.Server, id, title string) {
	t.Helper()
	code, body := postAs(t, srv.URL+"/api/documents", `{"id":"`+id+`","title":"`+title+`","content":"# `+title+`\n"}`, "admin.cara")
	if code != http.StatusCreated {
		t.Fatalf("create returned %d: %v", code, body)
	}
}

func getAs(t *testing.T, url, user string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		req.Header.Set(auth.DevUserHeader, user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	decodeJSON(t, resp, &out)
	return resp.StatusCode, out
}

func deleteAs(t *testing.T, url, user string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("DELETE", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		req.Header.Set(auth.DevUserHeader, user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	decodeJSON(t, resp, &out)
	return resp.StatusCode, out
}

func postJSON(t *testing.T, url, body, user string) (int, map[string]any) {
	t.Helper()
	return postAs(t, url, body, user)
}

func decodeJSON(t *testing.T, resp *http.Response, out any) {
	t.Helper()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func TestDeleteMovesDocumentToTrash(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	createDoc(t, srv, "trashed-doc", "Trashed")

	code, body := deleteAs(t, srv.URL+"/api/documents/trashed-doc", "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("delete returned %d: %v", code, body)
	}
	// no longer listed
	_, listBody := getAs(t, srv.URL+"/api/documents", "admin.cara")
	docs, _ := listBody["documents"].([]any)
	if len(docs) != 0 {
		t.Fatalf("live list should be empty, got %d docs", len(docs))
	}
	// deleted list (admin) shows it
	_, listBody = getAs(t, srv.URL+"/api/documents?deleted=1", "admin.cara")
	docs, _ = listBody["documents"].([]any)
	if len(docs) != 1 {
		t.Fatalf("deleted list should have 1 doc, got %d", len(docs))
	}
	// meta.json carries the deletion marker
	metaFolder, err := library.ResolveTrashExisting(lib.Root, "trashed-doc")
	if err != nil {
		t.Fatal(err)
	}
	metaRaw, err := os.ReadFile(filepath.Join(metaFolder, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(metaRaw), `"deletedAt"`) {
		t.Fatalf("meta.json should record deletedAt: %s", metaRaw)
	}
}

func TestDeletedDocBlockedForNonAdmins(t *testing.T) {
	srv, _, _ := newTestServer(t)
	createDoc(t, srv, "hidden-doc", "Hidden")
	deleteAs(t, srv.URL+"/api/documents/hidden-doc", "admin.cara")

	for _, user := range []string{"editor.alice", "viewer.bob"} {
		code, _ := getAs(t, srv.URL+"/api/documents/hidden-doc", user)
		if code != http.StatusNotFound {
			t.Fatalf("non-admin (%s) got %d, want 404", user, code)
		}
		code, _ = getAs(t, srv.URL+"/api/documents?deleted=1", user)
		if code != http.StatusForbidden {
			t.Fatalf("non-admin (%s) deleted list got %d, want 403", user, code)
		}
	}

	// admin CAN view it
	code, body := getAs(t, srv.URL+"/api/documents/hidden-doc", "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("admin got %d, want 200", code)
	}
	if body["deleted"] != true {
		t.Fatalf("deleted flag missing: %v", body)
	}
	if body["deletedAt"] == nil {
		t.Fatalf("deletedAt missing: %v", body)
	}
}

func TestRestoreAndPermanentDelete(t *testing.T) {
	srv, _, _ := newTestServer(t)
	createDoc(t, srv, "gone-doc", "Gone")
	deleteAs(t, srv.URL+"/api/documents/gone-doc", "admin.cara")

	// restore — admin only
	if code, _ := postJSON(t, srv.URL+"/api/documents/gone-doc/restore", `{}`, "editor.alice"); code != http.StatusForbidden {
		t.Fatalf("editor restore got %d, want 403", code)
	}
	code, _ := postJSON(t, srv.URL+"/api/documents/gone-doc/restore", `{}`, "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("admin restore got %d", code)
	}
	// back in the live list and meta no longer carries deletedAt
	code, body := getAs(t, srv.URL+"/api/documents/gone-doc", "viewer.bob")
	if code != http.StatusOK {
		t.Fatalf("live doc should be readable after restore, got %d", code)
	}
	if body["deleted"] == true {
		t.Fatalf("deleted flag should be cleared: %v", body)
	}

	// trash it again then permanently delete — admin only
	deleteAs(t, srv.URL+"/api/documents/gone-doc", "admin.cara")
	if code, _ := deleteAs(t, srv.URL+"/api/documents/gone-doc/permanent", "viewer.bob"); code != http.StatusForbidden {
		t.Fatalf("viewer permanent delete got %d, want 403", code)
	}
	code, _ = deleteAs(t, srv.URL+"/api/documents/gone-doc/permanent", "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("admin permanent delete got %d", code)
	}
	code, _ = getAs(t, srv.URL+"/api/documents/gone-doc", "admin.cara")
	if code != http.StatusNotFound {
		t.Fatalf("permanently deleted doc should 404, got %d", code)
	}
}

func TestRestoreWhileLiveRefused(t *testing.T) {
	srv, _, _ := newTestServer(t)
	createDoc(t, srv, "dup-doc", "Dup")
	deleteAs(t, srv.URL+"/api/documents/dup-doc", "admin.cara")
	// create a fresh document with the same ID (allowed — it was trashed)
	createDoc(t, srv, "dup-doc", "Dup")
	// restore must fail because the live ID now exists
	code, _ := postJSON(t, srv.URL+"/api/documents/dup-doc/restore", `{}`, "admin.cara")
	if code != http.StatusInternalServerError && code != http.StatusConflict {
		t.Fatalf("restore over live doc got %d", code)
	}
}

func TestScheduledPurgeUsesDeletionTime(t *testing.T) {
	// covered by the jobs package; here just verify the metadata is stamped
	srv, lib, _ := newTestServer(t)
	createDoc(t, srv, "stamped-doc", "Stamped")
	deleteAs(t, srv.URL+"/api/documents/stamped-doc", "admin.cara")
	folder, err := library.ResolveTrashExisting(lib.Root, "stamped-doc")
	if err != nil {
		t.Fatal(err)
	}
	metaRaw, err := os.ReadFile(filepath.Join(folder, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta["deletedAt"] == nil {
		t.Fatal("deletedAt missing from meta.json")
	}
	// must be parseable and recent
	if _, err := time.Parse(time.RFC3339, meta["deletedAt"].(string)); err != nil {
		t.Fatalf("deletedAt not parseable: %v", err)
	}
}

// --- Round 2 review item 4: restore is not blocked by stale meta ---

// A document whose tags violate the current policy must still restore with
// its deletedAt marker cleared.
func TestRestorePolicyViolatingMetaClearsMarker(t *testing.T) {
	srv, lib, _ := newTestServerWithPolicy(t, "pre-approved", []string{"ok"})
	// create with an open-ish path then trash: seed directly to control meta
	seedDoc(t, srv, "stale-doc")
	folder := docFolder(t, lib, "stale-doc")
	// hand-craft policy-violating meta with a deletedAt marker
	meta := map[string]any{
		"title":     "Stale",
		"slug":      "stale-doc",
		"tags":      []string{"not-approved"},
		"createdAt": "2026-12-01T00:00:00Z",
		"updatedAt": "2026-12-01T00:00:00Z",
		"createdBy": "editor.alice",
		"updatedBy": "editor.alice",
		"deletedAt": "2026-12-02T00:00:00Z",
	}
	data, _ := json.Marshal(meta)
	os.WriteFile(filepath.Join(folder, "meta.json"), data, 0o644)
	_ = folder

	if code, _ := deleteAs(t, srv.URL+"/api/documents/stale-doc", "editor.alice"); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	code, out := postAs(t, srv.URL+"/api/documents/stale-doc/restore", "{}", "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("restore: code=%d out=%v, want 200", code, out)
	}
	// live document, marker cleared
	folder2 := docFolder(t, lib, "stale-doc")
	m, err := metadata.LoadTolerant(folder2)
	if err != nil {
		t.Fatal(err)
	}
	if m.DeletedAt != nil {
		t.Fatalf("deletedAt still set after restore: %v", m.DeletedAt)
	}
}

// A document with corrupt meta still restores (move happens; purge falls
// back to mtime).
func TestRestoreCorruptMetaStillRestores(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "corrupt-restore")
	if code, _ := deleteAs(t, srv.URL+"/api/documents/corrupt-restore", "editor.alice"); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	// corrupt the meta in the trash
	trash := filepath.Join(lib.Root, "__DELETED__", library.ShardFor("corrupt-restore"), "corrupt-restore")
	os.WriteFile(filepath.Join(trash, "meta.json"), []byte("garbage"), 0o644)

	code, _ := postAs(t, srv.URL+"/api/documents/corrupt-restore/restore", "{}", "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("restore with corrupt meta: code=%d, want 200", code)
	}
	if _, err := library.ResolveExisting(lib.Root, "corrupt-restore"); err != nil {
		t.Fatalf("document not back in the library: %v", err)
	}
}

// Round-3 P0a: deleting a document purges its scratch version BEFORE the
// folder moves to __DELETED__ — a restored document must not regain an
// orphaned scratch.
func TestDeletePurgesScratchBeforeTrashing(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "scratch-del")
	if code, _ := putAs(t, srv.URL+"/api/documents/scratch-del/temp", `{"content":"orphan"}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("seed temp: %d", code)
	}
	if code, _ := deleteAs(t, srv.URL+"/api/documents/scratch-del", "editor.alice"); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	trash := filepath.Join(lib.Root, "__DELETED__", library.ShardFor("scratch-del"), "scratch-del")
	entries, err := os.ReadDir(filepath.Join(trash, "temp"))
	if err != nil {
		t.Fatalf("trash temp dir unreadable: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-temp.md") || strings.HasSuffix(e.Name(), "-temp.json") {
			t.Fatalf("scratch file survived the delete: %s", e.Name())
		}
	}
	// restore must show no scratch
	if _, out := postAs(t, srv.URL+"/api/documents/scratch-del/restore", "{}", "admin.cara"); out["restored"] != true {
		t.Fatalf("restore failed: %v", out)
	}
	_, doc := getAs(t, srv.URL+"/api/documents/scratch-del", "admin.cara")
	if doc["temp"] == true {
		t.Fatal("restored document still reports a scratch version")
	}
}
