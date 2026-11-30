package auth

import (
	"net/http"
	"testing"
)

func testRequest(c Claim) *http.Request {
	r, _ := http.NewRequest("GET", "http://localhost/", nil)
	return WithClaims(r, c)
}

func TestClaimsFromRequest(t *testing.T) {
	r := testRequest(Claim{Username: "alice", Role: RoleEditor})
	c, err := ClaimsFromRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	if c.Username != "alice" || c.Role != RoleEditor {
		t.Fatalf("claim = %+v", c)
	}
}

func TestClaimsMissing(t *testing.T) {
	r, _ := http.NewRequest("GET", "http://localhost/", nil)
	_, err := ClaimsFromRequest(r)
	if err == nil {
		t.Fatal("expected error for missing claims")
	}
}

func TestClaimsInvalidRole(t *testing.T) {
	r := testRequest(Claim{Username: "alice", Role: "root"})
	_, err := ClaimsFromRequest(r)
	if err == nil {
		t.Fatal("expected error for invalid role")
	}
}

func TestGuardViewer(t *testing.T) {
	r := testRequest(Claim{Username: "bob", Role: RoleViewer})
	c, err := Guard(r, RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	if c.Username != "bob" {
		t.Fatalf("claim = %+v", c)
	}
}

func TestGuardDenied(t *testing.T) {
	r := testRequest(Claim{Username: "bob", Role: RoleViewer})
	_, err := Guard(r, RoleEditor)
	if err == nil {
		t.Fatal("expected error for viewer->editor")
	}
}

func TestGuardAdminBypass(t *testing.T) {
	r := testRequest(Claim{Username: "cara", Role: RoleAdmin})
	if _, err := Guard(r, RoleEditor); err != nil {
		t.Fatal(err)
	}
	if _, err := Guard(r, RoleAdmin); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureDevMode(t *testing.T) {
	if err := EnsureDevMode("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDevMode("localhost"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDevMode("0.0.0.0"); err == nil {
		t.Fatal("expected refusal for 0.0.0.0")
	}
	if err := EnsureDevMode(""); err != nil {
		t.Fatal(err)
	}
}

func TestDevAccountFromRequest(t *testing.T) {
	r := testRequest(Claim{Username: "alice", Role: RoleEditor})
	a, err := DevAccountFromRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	if a.Username != "alice" || a.Role != RoleEditor {
		t.Fatalf("account = %+v", a)
	}
}
