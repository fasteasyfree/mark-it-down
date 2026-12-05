package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// rawCall performs a request with an explicitly-supplied identity ("" = no
// X-Dev-User header at all, i.e. unauthenticated).
func rawCall(t *testing.T, method, url, user, contentType, body string) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if user != "" {
		req.Header.Set("X-Dev-User", user)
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

// seedDoc creates a document as an editor so role probes have something to hit.
func seedDoc(t *testing.T, srv *httptest.Server, id string) {
	t.Helper()
	code, out := postAs(t, srv.URL+"/api/documents", `{"id":"`+id+`","title":"Seed","content":"x"}`, "editor.alice")
	if code != http.StatusCreated {
		t.Fatalf("seed create %s: code=%d out=%v", id, code, out)
	}
}

func TestHealthAndAuthEndpointsOpen(t *testing.T) {
	srv, _, _ := newTestServer(t)
	if code, _ := rawCall(t, http.MethodGet, srv.URL+"/api/health", "", "", ""); code != http.StatusOK {
		t.Fatalf("health without identity: %d", code)
	}
	if code, _ := rawCall(t, http.MethodGet, srv.URL+"/api/auth/accounts", "", "", ""); code != http.StatusOK {
		t.Fatalf("auth/accounts without identity: %d", code)
	}
}

func TestUnauthenticatedReadsRejected(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "authz-doc")
	for _, url := range []string{
		srv.URL + "/api/documents",
		srv.URL + "/api/documents/authz-doc",
		srv.URL + "/api/search?q=x",
	} {
		if code, _ := rawCall(t, http.MethodGet, url, "", "", ""); code != http.StatusUnauthorized {
			t.Fatalf("GET %s without identity: code=%d, want 401", url, code)
		}
	}
}

func TestUnauthenticatedMutationsRejected(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "authz-doc")
	calls := []struct{ method, path, body string }{
		{http.MethodPost, "/api/documents", `{"id":"other","title":"X","content":"y"}`},
		{http.MethodPut, "/api/documents/authz-doc", `{"content":"y"}`},
		{http.MethodPatch, "/api/documents/authz-doc", `{"title":"Hijack"}`},
		{http.MethodDelete, "/api/documents/authz-doc", ""},
		{http.MethodPost, "/api/documents/authz-doc/lock", `{}`},
		{http.MethodPut, "/api/documents/authz-doc/temp", `{"content":"sneaky"}`},
		{http.MethodDelete, "/api/documents/authz-doc/temp", ""},
	}
	for _, c := range calls {
		code, _ := rawCall(t, c.method, srv.URL+c.path, "", "application/json", c.body)
		if code != http.StatusUnauthorized {
			t.Fatalf("%s %s without identity: code=%d, want 401", c.method, c.path, code)
		}
	}
	// The document must be untouched.
	code, doc := getAs(t, srv.URL+"/api/documents/authz-doc", "editor.alice")
	if code != http.StatusOK || doc["title"] != "Seed" {
		t.Fatalf("document mutated by anonymous caller: %v %v", code, doc)
	}
}

func TestViewerMutationsForbidden(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "authz-doc")
	viewer := "viewer.bob"
	calls := []struct{ method, path, body string }{
		{http.MethodPost, "/api/documents", `{"id":"viewer-doc","title":"X","content":"y"}`},
		{http.MethodPut, "/api/documents/authz-doc", `{"content":"viewer edit"}`},
		{http.MethodPatch, "/api/documents/authz-doc", `{"title":"viewer rename"}`},
		{http.MethodDelete, "/api/documents/authz-doc", ""},
		{http.MethodPost, "/api/documents/authz-doc/lock", `{}`},
		{http.MethodPut, "/api/documents/authz-doc/temp", `{"content":"sneaky"}`},
		{http.MethodDelete, "/api/documents/authz-doc/temp", ""},
	}
	for _, c := range calls {
		code, _ := rawCall(t, c.method, srv.URL+c.path, viewer, "application/json", c.body)
		if code != http.StatusForbidden {
			t.Fatalf("%s %s as viewer: code=%d, want 403", c.method, c.path, code)
		}
	}
	code, doc := getAs(t, srv.URL+"/api/documents/authz-doc", "editor.alice")
	if code != http.StatusOK || doc["title"] != "Seed" || doc["body"] != "x" {
		t.Fatalf("document mutated by viewer: %v %v", code, doc)
	}
}

func TestViewerCanReadAndSearch(t *testing.T) {
	srv, _, _ := newTestServer(t)
	seedDoc(t, srv, "authz-doc")
	viewer := "viewer.bob"
	for _, path := range []string{
		"/api/documents",
		"/api/documents/authz-doc",
		"/api/documents/authz-doc/history",
		"/api/search?q=x",
		"/api/config/locks",
	} {
		if code, _ := rawCall(t, http.MethodGet, srv.URL+path, viewer, "", ""); code != http.StatusOK {
			t.Fatalf("GET %s as viewer: code=%d, want 200", path, code)
		}
	}
}
