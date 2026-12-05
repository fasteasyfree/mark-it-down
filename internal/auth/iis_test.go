package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func iisServer(t *testing.T, opts IISOptions) *httptest.Server {
	t.Helper()
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ClaimsFromRequest(r)
		if err != nil {
			http.Error(w, "no claims", 500)
			return
		}
		w.Write([]byte(c.Username + ":" + string(c.Role)))
	})
	return httptest.NewServer(IISMiddleware(opts, inner))
}

func get(t *testing.T, url string, headers map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n])
}

func TestIISMiddleware(t *testing.T) {
	opts := IISOptions{
		UserHeader:   "X-Auth-User",
		GroupsHeader: "X-Auth-Groups",
		SharedSecret: "s3cret-token-value!",
		ExpectedGroups: map[string]string{
			"MARKITDOWN\\ADMINS":  "admin",
			"MARKITDOWN\\EDITORS": "editor",
			"MARKITDOWN\\VIEWERS": "viewer",
		},
	}
	srv := iisServer(t, opts)
	defer srv.Close()

	good := map[string]string{TokenHeader: opts.SharedSecret}

	// no token / wrong token → 401
	if code, _ := get(t, srv.URL+"/", map[string]string{"X-Auth-User": "D\\alice"}); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := get(t, srv.URL+"/", map[string]string{TokenHeader: "wrong", "X-Auth-User": "D\\alice"}); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	// valid token but no user → 401
	h := map[string]string{}
	for k, v := range good {
		h[k] = v
	}
	if code, _ := get(t, srv.URL+"/", h); code != 401 {
		t.Fatalf("no user: %d", code)
	}
	// mapped groups → role (case-insensitive, order-independent, strongest wins)
	h["X-Auth-User"] = `MARKITDOWN\alice`
	h["X-Auth-Groups"] = `others;markitdown\viewers;MarkItDown\Editors`
	code, body := get(t, srv.URL+"/", h)
	if code != 200 || body != `MARKITDOWN\alice:editor` {
		t.Fatalf("editor mapping: %d %q", code, body)
	}
	h["X-Auth-Groups"] = `markitdown\viewers;markitdown\admins`
	if _, body := get(t, srv.URL+"/", h); body != `MARKITDOWN\alice:admin` {
		t.Fatalf("strongest wins: %q", body)
	}
	// unmatched groups, no fallback → 403
	h["X-Auth-Groups"] = `domain users`
	if code, _ := get(t, srv.URL+"/", h); code != 403 {
		t.Fatalf("unmapped: %d", code)
	}
	// unmatched groups with fallback → fallback role
	opts.FallbackRole = RoleViewer
	srv2 := iisServer(t, opts)
	defer srv2.Close()
	h["X-Auth-Groups"] = `domain users`
	if code, body := get(t, srv2.URL+"/", h); code != 200 || body != `MARKITDOWN\alice:viewer` {
		t.Fatalf("fallback: %d %q", code, body)
	}
	// invalid identities rejected at the validator level (the Go http
	// client itself refuses newline-bearing header values, so exercise
	// validIISUser directly)
	for _, bad := range []string{"path/user", "bad\nuser", "", string([]rune{0x01}), strings.Repeat("x", 257)} {
		if validIISUser(bad) {
			t.Fatalf("validIISUser accepted %q", bad)
		}
	}
	for _, ok := range []string{`MARKITDOWN\alice`, "alice@domain.example", "a-b_c.d"} {
		if !validIISUser(ok) {
			t.Fatalf("validIISUser rejected %q", ok)
		}
	}
}

func TestRoleForGroups(t *testing.T) {
	roles := map[string]Role{"a": RoleViewer, "b": RoleAdmin}
	if got := roleForGroups("a;b", roles, ""); got != RoleAdmin {
		t.Fatalf("got %q", got)
	}
	if got := roleForGroups("", roles, RoleEditor); got != RoleEditor {
		t.Fatalf("fallback got %q", got)
	}
	if got := roleForGroups("zzz", roles, ""); got != "" {
		t.Fatalf("deny got %q", got)
	}
}

// /api/health stays open for probes (no token required).
func TestIISHealthExempt(t *testing.T) {
	opts := IISOptions{UserHeader: "X-Auth-User", GroupsHeader: "X-Auth-Groups", SharedSecret: "s"}
	srv := httptest.NewServer(IISMiddleware(opts, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/api/health", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health: %d", resp.StatusCode)
	}
}
