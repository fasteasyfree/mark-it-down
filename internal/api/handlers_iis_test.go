package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
)

// Round-3 P2: the full handler stack behind the IIS trusted-header
// middleware — the role gates behave identically to dev mode.
func newIISTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	lib, err := library.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lm := locks.New(30*time.Minute, 5*time.Minute)
	metaSvc := &MetaService{TagsPolicy: "open"}
	h := NewHandlers(Deps{Library: lib, Meta: metaSvc, LockMgr: lm, RequireAuth: true})
	opts := auth.IISOptions{
		UserHeader:   "X-Auth-User",
		GroupsHeader: "X-Auth-Groups",
		SharedSecret: "integration-test-secret",
		ExpectedGroups: map[string]string{
			"MKD\\ADMINS":  "admin",
			"MKD\\EDITORS": "editor",
			"MKD\\VIEWERS": "viewer",
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", auth.IISMiddleware(opts, http.HandlerFunc(h.Handle)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func iisReq(t *testing.T, method, url, body, user, groups string) (int, string) {
	t.Helper()
	var rdr *strings.Reader
	if body == "" {
		rdr = strings.NewReader("")
	} else {
		rdr = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, rdr)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.TokenHeader, "integration-test-secret")
	if user != "" {
		req.Header.Set("X-Auth-User", user)
	}
	if groups != "" {
		req.Header.Set("X-Auth-Groups", groups)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := new(strings.Builder)
	var b [512]byte
	for {
		n, err := resp.Body.Read(b[:])
		buf.Write(b[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, buf.String()
}

func TestIISModeEndToEnd(t *testing.T) {
	srv := newIISTestServer(t)

	// no proxy token → 401 even with a user header
	req, _ := http.NewRequest("GET", srv.URL+"/api/documents", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", resp.StatusCode)
	}

	// viewer: reads OK, mutations 403
	code, _ := iisReq(t, "GET", srv.URL+"/api/documents", "", `MKD\bob`, `mkd\viewers`)
	if code != http.StatusOK {
		t.Fatalf("viewer list: %d", code)
	}
	code, _ = iisReq(t, "POST", srv.URL+"/api/documents/", `{"id":"iis-doc","title":"I","content":"x"}`, `MKD\bob`, `mkd\viewers`)
	if code != http.StatusForbidden {
		t.Fatalf("viewer create: %d", code)
	}
	// editor: can create
	code, _ = iisReq(t, "POST", srv.URL+"/api/documents/", `{"id":"iis-doc","title":"I","content":"x"}`, `MKD\alice`, `mkd\editors`)
	if code != http.StatusCreated {
		t.Fatalf("editor create: %d", code)
	}
	// unmapped groups → 403
	code, _ = iisReq(t, "GET", srv.URL+"/api/management/jobs", "", `MKD\alice`, `domain users`)
	if code != http.StatusForbidden {
		t.Fatalf("unmapped mgmt: %d", code)
	}
	// admin group maps to admin: the admin-only deleted view is reachable
	// (the non-admin list above must 403 on the same query)
	code, _ = iisReq(t, "GET", srv.URL+"/api/documents?deleted=1", "", `MKD\bob`, `mkd\viewers`)
	if code != http.StatusForbidden {
		t.Fatalf("viewer deleted view: %d", code)
	}
	code, _ = iisReq(t, "GET", srv.URL+"/api/documents?deleted=1", "", `MKD\cara`, `mkd\admins`)
	if code != http.StatusOK {
		t.Fatalf("admin deleted view: %d", code)
	}
	// forged X-Dev-User header is ignored (no dev claims injected)
	req, _ = http.NewRequest("DELETE", srv.URL+"/api/documents/iis-doc", nil)
	req.Header.Set(auth.TokenHeader, "integration-test-secret")
	req.Header.Set("X-Dev-User", "admin.cara")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged dev header: %d, want 401 (no claims without proxy headers)", resp.StatusCode)
	}
}
