// Package auth derives roles from injected dev claims (spec §9).
// Production IIS claim parsing is intentionally not implemented here; this
// project runs in dev mode only.
package auth

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Role is a derived role (spec §2.6).
type Role string

const (
	RoleViewer Role = "viewer"
	RoleEditor Role = "editor"
	RoleAdmin  Role = "admin"
)

// Claim is the identity + role pair derived for a request.
type Claim struct {
	Username string
	Role     Role
}

// DevAccount is a dev-mode test account (spec §7).
type DevAccount struct {
	Username string
	Role     Role
}

// ContextKey is the request context key carrying claims.
type ContextKey struct{}

// ClaimsFromRequest returns the claims for a request.
func ClaimsFromRequest(r *http.Request) (Claim, error) {
	if r == nil {
		return Claim{}, fmt.Errorf("missing request")
	}
	c, ok := r.Context().Value(ContextKey{}).(Claim)
	if !ok {
		return Claim{}, fmt.Errorf("missing claims (dev mode)")
	}
	if c.Username == "" {
		return Claim{}, fmt.Errorf("missing username")
	}
	if c.Role != RoleViewer && c.Role != RoleEditor && c.Role != RoleAdmin {
		return Claim{}, fmt.Errorf("invalid role %q", c.Role)
	}
	return c, nil
}

// WithClaims returns a request carrying the given claims in its context.
func WithClaims(r *http.Request, c Claim) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ContextKey{}, c))
}

// Guard rejects the request if the role does not satisfy minimum.
func Guard(r *http.Request, minimum Role) (Claim, error) {
	c, err := ClaimsFromRequest(r)
	if err != nil {
		return Claim{}, err
	}
	if rank(c.Role) < rank(minimum) {
		return c, fmt.Errorf("insufficient role %q (required %q)", c.Role, minimum)
	}
	return c, nil
}

func rank(r Role) int {
	switch r {
	case RoleViewer:
		return 1
	case RoleEditor:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// DevAccountFromRequest returns the dev account from the request context.
func DevAccountFromRequest(r *http.Request) (DevAccount, error) {
	c, err := ClaimsFromRequest(r)
	if err != nil {
		return DevAccount{}, err
	}
	return DevAccount{Username: c.Username, Role: c.Role}, nil
}

// EnsureDevMode rejects startup if the environment looks non-localhost
// (spec §9 dev mode). Detection is a heuristic; the exact mechanism is
// (OPEN) in the technical spec.
func EnsureDevMode(host string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return nil // default: localhost
	}
	if strings.HasPrefix(host, "127.") || host == "localhost" || host == "::1" || host == "::" {
		return nil
	}
	if strings.HasPrefix(host, "0.0.0.0") {
		return fmt.Errorf("dev mode refuses to bind to %q — use localhost (spec §9)", host)
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("dev mode refuses to bind to %q — use localhost (spec §9)", host)
	}
	return nil // hostname with dots (e.g. a dedicated dev host) is accepted; review before prod
}
