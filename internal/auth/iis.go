// iis.go implements authMode "iis": identity from trusted reverse-proxy
// headers injected by IIS (Windows Authentication + Application Request
// Routing). The proxy proves its identity with a shared-secret token header;
// group membership (semicolon-separated) maps to roles through the
// expectedGroups config (strongest role wins). See docs/iis-proxy.md.
package auth

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// TokenHeader carries the proxy's shared secret. Fixed name so the IIS
// outbound rule and the app agree without configuration drift.
const TokenHeader = "X-Auth-Token"

// IISOptions configures the trusted-header middleware.
type IISOptions struct {
	UserHeader     string            // request header carrying DOMAIN\user
	GroupsHeader   string            // request header carrying G1;G2;...
	SharedSecret   string            // expected X-Auth-Token value
	ExpectedGroups map[string]string // group name -> role (case-insensitive keys)
	FallbackRole   Role              // "" = deny unmatched users
}

// IISMiddleware builds Claims from the proxy-injected headers. Requests
// without a valid token get 401; authenticated users without a mappable
// role get 403 (unless a fallback role is configured).
func IISMiddleware(opts IISOptions, next http.Handler) http.Handler {
	roles := make(map[string]Role, len(opts.ExpectedGroups))
	for g, r := range opts.ExpectedGroups {
		roles[strings.ToLower(strings.TrimSpace(g))] = Role(r)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Health probes stay open (matches dev mode: the claim gate inside
		// the router exempts /api/health too).
		if r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		token := r.Header.Get(TokenHeader)
		if token == "" ||
			subtle.ConstantTimeCompare([]byte(token), []byte(opts.SharedSecret)) != 1 {
			http.Error(w, `{"error":"missing or invalid proxy token"}`, http.StatusUnauthorized)
			return
		}
		user := strings.TrimSpace(r.Header.Get(opts.UserHeader))
		if user == "" || !validIISUser(user) {
			http.Error(w, `{"error":"missing or invalid authenticated user"}`, http.StatusUnauthorized)
			return
		}
		role := roleForGroups(r.Header.Get(opts.GroupsHeader), roles, opts.FallbackRole)
		if role == "" {
			http.Error(w, `{"error":"no role mapping for this user's groups"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, WithClaims(r, Claim{Username: user, Role: role}))
	})
}

// validIISUser rejects values that cannot be a Windows/UPN identity:
// control characters, path separators and header injection.
func validIISUser(user string) bool {
	if user == "" || len(user) > 256 {
		return false
	}
	for _, r := range user {
		// reject control chars and path separators; '/' cannot appear in a
		// Windows identity (backslash DOMAIN\user is legal)
		if r < 0x20 || r == 0x7F || r == '/' {
			return false
		}
	}
	return true
}

// roleForGroups maps presented groups to the strongest configured role.
// Returns "" when nothing maps and no fallback is set.
func roleForGroups(groupsHeader string, roles map[string]Role, fallback Role) Role {
	best := Role("")
	for _, g := range strings.Split(groupsHeader, ";") {
		g = strings.ToLower(strings.TrimSpace(g))
		if g == "" {
			continue
		}
		if r, ok := roles[g]; ok && rank(r) > rank(best) {
			best = r
		}
	}
	if best == "" {
		best = fallback
	}
	return best
}
