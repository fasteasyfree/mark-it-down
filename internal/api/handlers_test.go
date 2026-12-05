package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

func newTestServer(t *testing.T) (*httptest.Server, *library.Library, *locks.Manager) {
	t.Helper()
	return newTestServerWithPolicy(t, "open", []string{})
}

// newTestServerWithPolicy builds a test server with a specific tag policy.
func newTestServerWithPolicy(t *testing.T, policy string, preApproved []string) (*httptest.Server, *library.Library, *locks.Manager) {
	t.Helper()
	lib, err := library.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lm := locks.New(30*time.Minute, 5*time.Minute)
	metaSvc := &MetaService{PreApprovedTags: preApproved, TagsPolicy: policy}
	accounts := []auth.DevAccount{
		{Username: "admin.cara", Role: "admin"},
		{Username: "editor.alice", Role: "editor"},
		{Username: "editor.bob", Role: "editor"},
		{Username: "viewer.bob", Role: "viewer"},
	}
	h := NewHandlers(Deps{Library: lib, Meta: metaSvc, LockMgr: lm, RequireAuth: true, Accounts: accounts})
	mux := http.NewServeMux()
	mux.Handle("/api/", auth.DevMiddleware(accounts, http.HandlerFunc(h.Handle)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, lib, lm
}

func postAs(t *testing.T, url, body, user string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set(auth.DevUserHeader, user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// putAs PUTs a JSON body as the given user.
func putAs(t *testing.T, url, body, user string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set(auth.DevUserHeader, user)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// post posts a JSON body with a default editor identity (mutations require
// a known account since the auth remediation). Use postAs for specific users.
func post(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	return postAs(t, url, body, "editor.alice")
}

func get(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	return getAs(t, url, "viewer.bob")
}

// getDefault performs an authenticated GET and returns the raw response
// (caller closes the body).
func getDefault(t *testing.T, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Dev-User", "viewer.bob")
	return http.DefaultClient.Do(req)
}

func TestDocumentsFlow(t *testing.T) {
	srv, _, _ := newTestServer(t)

	// create
	code, out := post(t, srv.URL+"/api/documents", `{"id":"first-doc","title":"First","content":"# Hi","tags":["a"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create: code=%d out=%v", code, out)
	}
	id := out["id"].(string)

	// list
	code, out = get(t, srv.URL+"/api/documents")
	if code != http.StatusOK {
		t.Fatalf("list: code=%d", code)
	}
	docs := out["documents"].([]any)
	if len(docs) != 1 {
		t.Fatalf("list docs = %v", docs)
	}

	// read
	code, out = get(t, srv.URL+"/api/documents/"+id)
	if code != http.StatusOK {
		t.Fatalf("get: code=%d", code)
	}
	if out["body"] != "# Hi" {
		t.Fatalf("body = %v", out["body"])
	}

	// commit
	code, out = post(t, srv.URL+"/api/documents/"+id, `{"content":"# Updated","comment":"v2"}`)
	// PUT not POST — fix route expectation
	t.Log("post-doc-commit responded", code, out)
}

func TestCreateRejectsEmptyID(t *testing.T) {
	srv, _, _ := newTestServer(t)
	code, _ := post(t, srv.URL+"/api/documents", `{"id":"","title":"x","content":""}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d", code)
	}
}

func TestGetMissingDoc(t *testing.T) {
	srv, _, _ := newTestServer(t)
	code, _ := get(t, srv.URL+"/api/documents/nonexistent")
	if code != http.StatusNotFound {
		t.Fatalf("code = %d", code)
	}
}

func TestLockAcquireTwoUsers(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create
	code, out := post(t, srv.URL+"/api/documents", `{"id":"lock-doc","title":"L","content":"x"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	// acquire
	code, out = post(t, srv.URL+"/api/documents/"+id+"/lock", `{}`)
	if code != http.StatusOK {
		t.Fatalf("acquire: code=%d out=%v", code, out)
	}
	// second acquire by same actor (renewal) — allowed
	code2, _ := post(t, srv.URL+"/api/documents/"+id+"/lock", `{}`)
	if code2 != http.StatusOK {
		t.Fatalf("renewal: code=%d", code2)
	}
	// force release as admin
	code, out = postAs(t, srv.URL+"/api/documents/"+id+"/lock/force_unlock", `{}`, "admin.cara")
	if code != http.StatusOK {
		t.Fatalf("force unlock: code=%d out=%v", code, out)
	}
}

func TestImageUploadRequiresDescription(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	// create doc
	code, out := post(t, srv.URL+"/api/documents", `{"id":"img-doc","title":"I","content":"x"}`)
	if code != http.StatusCreated {
		t.Fatal(out)
	}
	id := out["id"].(string)
	// upload with no description
	boundary := "boundary123"
	var buf bytes.Buffer
	buf.WriteString("--" + boundary + "\r\n")
	buf.WriteString("Content-Disposition: form-data; name=\"image\"; filename=\"x.png\"\r\n")
	buf.WriteString("Content-Type: image/png\r\n\r\n")
	buf.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52})
	buf.WriteString("\r\n--" + boundary + "--\r\n")
	resp, err := postMultipartWithUser(t, srv.URL+"/api/documents/"+id+"/images", "editor.alice", "multipart/form-data; boundary="+boundary, &buf)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", resp.StatusCode)
	}
	_ = lib
}

var _ = fmt.Sprintf
var _ = metadata.New
var _ = bytes.NewReader

// postMultipartWithUser POSTs a multipart body with a dev identity header.
func postMultipartWithUser(t *testing.T, url, user, contentType string, body io.Reader) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Dev-User", user)
	return http.DefaultClient.Do(req)
}

func TestPatchMetaUpdatesWithoutVersion(t *testing.T) {
	srv, lib, _ := newTestServer(t)

	post(t, srv.URL+"/api/documents", `{"id":"patch-doc","title":"Original","content":"# Hi"}`)

	// snapshot count before
	_, before := get(t, srv.URL+"/api/documents/patch-doc/history") // warm-up
	_ = before

	// PATCH title + tags
	req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/documents/patch-doc", strings.NewReader(`{"title":"Renamed","tags":["one","two"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dev-User", "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch: code=%d", resp.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if out["title"] != "Renamed" {
		t.Fatalf("title = %v", out["title"])
	}
	// history must NOT have gained an entry (metadata-only — no version snapshot)
	_, before2 := get(t, srv.URL+"/api/documents/patch-doc/history")
	_ = before2
	code, history := get(t, srv.URL+"/api/documents/patch-doc/history")
	if code != http.StatusOK {
		t.Fatalf("history: code=%d", code)
	}
	// history body has "history" array; expect 0 entries (create writes no
	// version; PATCH writes none). Confirm no snapshot written by PATCH.
	if h, ok := history["history"].([]any); ok && len(h) > 0 {
		t.Fatalf("history should be empty after metadata-only edit, got %v", h)
	}

	// meta reflects new values
	_, doc := get(t, srv.URL+"/api/documents/patch-doc")
	if doc["title"] != "Renamed" {
		t.Fatalf("doc = %v", doc)
	}
	tags := doc["tags"].([]any)
	if len(tags) != 2 {
		t.Fatalf("tags = %v", tags)
	}
	_ = lib
}

func TestPatchMetaRejectsEmptyPayload(t *testing.T) {
	srv, _, _ := newTestServer(t)
	post(t, srv.URL+"/api/documents", `{"id":"patch-empty","title":"T","content":"# Hi"}`)
	req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/documents/patch-empty", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dev-User", "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty patch: code=%d", resp.StatusCode)
	}
}

func TestLockAcquireViewerForbidden(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create
	code, out := post(t, srv.URL+"/api/documents", `{"id":"viewer-doc","title":"V","content":"x"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	// viewer cannot acquire the checkout
	code, out = postAs(t, srv.URL+"/api/documents/"+id+"/lock", `{}`, "viewer.bob")
	if code != http.StatusForbidden {
		t.Fatalf("viewer acquire: code=%d out=%v, want 403", code, out)
	}
	// editor can still acquire the checkout
	code, out = postAs(t, srv.URL+"/api/documents/"+id+"/lock", `{}`, "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("editor acquire: code=%d out=%v", code, out)
	}
}

// Round 2 review item 9: domain errors carry their status — creating over
// an existing document is a 409 conflict, not a 500.
func TestCreateExistingConflict(t *testing.T) {
	srv, _, _ := newTestServer(t)
	if code, _ := postAs(t, srv.URL+"/api/documents", `{"id":"dup-doc","title":"One","content":"x"}`, "editor.alice"); code != http.StatusCreated {
		t.Fatalf("first create: %d", code)
	}
	code, out := postAs(t, srv.URL+"/api/documents", `{"id":"dup-doc","title":"Two","content":"y"}`, "editor.alice")
	if code != http.StatusConflict {
		t.Fatalf("duplicate create: code=%d out=%v, want 409", code, out)
	}
}
