package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark-it-down/mark-it-down/internal/auth"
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

	code, out := putAs(t, srv.URL+"/api/documents/corrupt-put", `{"content":"# changed","comment":"c"}`, "editor.alice")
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

	code, out := putAs(t, srv.URL+"/api/documents/order-doc", `{"content":"# new","tags":["not-approved"],"comment":"c"}`, "editor.alice")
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

// --- Round 2 review item 1: commit validation precedes all writes ---

// A title-only PUT (no content) must be rejected and must NOT wipe
// current.md.
func TestCommitTitleOnlyRejectsNoWipe(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "title-only")
	folder := docFolder(t, lib, "title-only")

	code, out := putAs(t, srv.URL+"/api/documents/title-only", `{"title":"renamed","comment":"c"}`, "editor.alice")
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("title-only PUT: code=%d out=%v, want 422", code, out)
	}
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "x" {
		t.Fatalf("current.md was wiped by a title-only PUT: %q", body)
	}
	if after := historyEntries(t, srv, "title-only"); after != 0 {
		t.Fatalf("history grew: %d entries", after)
	}
}

// A commit without a comment must be rejected before any write.
func TestCommitNoCommentRejectsBeforeWrite(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "nocomment")
	folder := docFolder(t, lib, "nocomment")

	code, _ := putAs(t, srv.URL+"/api/documents/nocomment", `{"content":"# new"}`, "editor.alice")
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("comment-less commit: code=%d, want 422", code)
	}
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "x" {
		t.Fatalf("current.md changed despite rejection: %q", body)
	}
}

// An explicit empty content WITH a comment is a legal (if odd) commit.
func TestCommitEmptyContentWithCommentAllowed(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "empty-commit")
	folder := docFolder(t, lib, "empty-commit")

	code, _ := putAs(t, srv.URL+"/api/documents/empty-commit", `{"content":"","comment":"clearing"}`, "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("empty commit: code=%d, want 200", code)
	}
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "" {
		t.Fatalf("current.md = %q, want empty", body)
	}
}

// --- Round 2 review item 2: malformed temp JSON must not wipe scratch ---

func TestTempMalformedJSONRejected(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "temp-bad")
	folder := docFolder(t, lib, "temp-bad")

	// seed a scratch via the normal path
	if code, _ := putAs(t, srv.URL+"/api/documents/temp-bad/temp", `{"content":"precious scratch"}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("seed temp: %d", code)
	}
	// truncated JSON
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/temp-bad/temp", strings.NewReader(`{"content":`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed temp PUT: code=%d, want 400", resp.StatusCode)
	}
	got, _ := os.ReadFile(filepath.Join(folder, "temp"))
	entries, _ := os.ReadDir(filepath.Join(folder, "temp"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-temp.md") {
			data, _ := os.ReadFile(filepath.Join(folder, "temp", e.Name()))
			got = data
		}
	}
	if string(got) != "precious scratch" {
		t.Fatalf("scratch was wiped: %q", got)
	}
}

// A genuinely empty body remains tolerated (scratch cleared).
func TestTempEmptyBodyTolerated(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "temp-empty")
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/temp-empty/temp", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty temp PUT: code=%d, want 200", resp.StatusCode)
	}
}

// Round 2 review item 18: tag suggestions must include tags from documents
// whose meta predates the current policy (tolerant load on the read path).
func TestExistingTagsTolerantOfPolicyViolations(t *testing.T) {
	srv, lib, _ := newTestServerWithPolicy(t, "pre-approved", []string{"ok"})
	seedDoc(t, srv, "tags-doc")
	folder := docFolder(t, lib, "tags-doc")
	os.WriteFile(filepath.Join(folder, "meta.json"), []byte(`{
  "title": "Stale Tags", "slug": "tags-doc", "tags": ["legacy-only"],
  "createdAt": "2026-12-01T00:00:00Z", "updatedAt": "2026-12-01T00:00:00Z",
  "createdBy": "editor.alice", "updatedBy": "editor.alice"
}`), 0o644)

	code, out := getAs(t, srv.URL+"/api/tags", "admin.cara")
	if code != 200 {
		t.Fatalf("tags: code=%d", code)
	}
	found := false
	for _, tag := range out["existingTags"].([]any) {
		if tag == "legacy-only" {
			found = true
		}
	}
	if !found {
		t.Fatalf("legacy-only tag missing from suggestions: %v", out["existingTags"])
	}
}

// --- Round-3 P1: optimistic concurrency on commit ---

func docUpdatedAt(t *testing.T, srv *httptest.Server, id, user string) string {
	t.Helper()
	_, out := getAs(t, srv.URL+"/api/documents/"+id, user)
	ts, _ := out["updatedAt"].(string)
	if ts == "" {
		t.Fatalf("no updatedAt for %s", id)
	}
	return ts
}

// A stale baseUpdatedAt is rejected with 409 and nothing is written.
func TestCommitStaleBaseRejected(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "conc-doc")
	folder := docFolder(t, lib, "conc-doc")
	base := docUpdatedAt(t, srv, "conc-doc", "editor.alice")

	// Someone else commits (checkout not held by anyone in this test).
	code, _ := putAs(t, srv.URL+"/api/documents/conc-doc", `{"content":"# newer","comment":"other"}`, "editor.bob")
	if code != http.StatusOK {
		t.Fatalf("interloper commit: %d", code)
	}
	// The original editor now commits with the stale base → 409.
	code, out := putAs(t, srv.URL+"/api/documents/conc-doc",
		`{"content":"# mine","comment":"mine","baseUpdatedAt":"`+base+`"}`, "editor.alice")
	if code != http.StatusConflict {
		t.Fatalf("stale base: code=%d out=%v, want 409", code, out)
	}
	body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
	if string(body) != "# newer" {
		t.Fatalf("current.md was overwritten despite 409: %q", body)
	}
}

// A matching (or absent — grace release) base commits normally.
func TestCommitCurrentOrAbsentBaseAllowed(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "conc-ok")
	base := docUpdatedAt(t, srv, "conc-ok", "editor.alice")

	code, _ := putAs(t, srv.URL+"/api/documents/conc-ok",
		`{"content":"# v2","comment":"c","baseUpdatedAt":"`+base+`"}`, "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("current base: %d", code)
	}
	// absent base still allowed (one-release grace)
	code, _ = putAs(t, srv.URL+"/api/documents/conc-ok",
		`{"content":"# v3","comment":"c"}`, "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("absent base: %d", code)
	}
}

// Malformed baseUpdatedAt is a 400.
func TestCommitMalformedBaseRejected(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "conc-bad")
	code, _ := putAs(t, srv.URL+"/api/documents/conc-bad",
		`{"content":"# x","comment":"c","baseUpdatedAt":"not-a-date"}`, "editor.alice")
	if code != http.StatusBadRequest {
		t.Fatalf("malformed base: %d, want 400", code)
	}
}

// The review's exact scenario: A checks out, releases; B commits; A
// re-acquires (no lock held) and tries to commit the stale base → 409.
func TestCommitStaleAfterReleaseReacquire(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "seq-doc")
	if code, _ := postAs(t, srv.URL+"/api/documents/seq-doc/lock", "{}", "editor.alice"); code != http.StatusOK {
		t.Fatalf("A acquire: %d", code)
	}
	base := docUpdatedAt(t, srv, "seq-doc", "editor.alice")
	postAs(t, srv.URL+"/api/documents/seq-doc/lock/unlock", "{}", "editor.alice")

	if code, _ := putAs(t, srv.URL+"/api/documents/seq-doc", `{"content":"# B","comment":"B"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("B commit: %d", code)
	}
	postAs(t, srv.URL+"/api/documents/seq-doc/lock/unlock", "{}", "editor.bob")

	if code, _ := postAs(t, srv.URL+"/api/documents/seq-doc/lock", "{}", "editor.alice"); code != http.StatusOK {
		t.Fatalf("A re-acquire: %d", code)
	}
	code, _ := putAs(t, srv.URL+"/api/documents/seq-doc",
		`{"content":"# A stale","comment":"A","baseUpdatedAt":"`+base+`"}`, "editor.alice")
	if code != http.StatusConflict {
		t.Fatalf("A stale commit: %d, want 409", code)
	}
}
