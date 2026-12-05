// Package api wires the HTTP server, static file serving from web/,
// JSON handlers, and middleware (spec §8).
package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Server is the application HTTP server.
type Server struct {
	WebRoot string
	// apiRouter handles /api/*; may be nil during skeleton phases.
	apiRouter http.Handler
	// NoCache, when true, sets Cache-Control: no-store on static responses
	// (used in dev mode so stale assets are never served).
	NoCache bool
}

// New builds a Server whose static handler serves WebRoot, with API routes
// and default middleware.
func New(webRoot string, apiRouter http.Handler) *Server {
	return &Server{WebRoot: webRoot, apiRouter: apiRouter}
}

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Static files: serve everything not under /api from WebRoot.
	mux.HandleFunc("/", s.serveStatic)
	if s.apiRouter != nil {
		mux.Handle("/api/", s.apiRouter)
	}
	return s.withMiddleware(mux)
}

// securityCSP is a minimal content-security policy. 'unsafe-inline' is
// allowed for styles only (the theme system writes inline style attributes);
// scripts and other resources stay same-origin.
const securityCSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self'; object-src 'none'; frame-ancestors 'none'"

// withMiddleware wraps the mux with origin checks and baseline security
// headers on every response.
func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && !isAllowedOrigin(r.Host, origin) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", securityCSP)
		next.ServeHTTP(w, r)
	})
}

func isAllowedOrigin(host, origin string) bool {
	// Allow same-origin requests (no Origin header typical for same-origin).
	if host == "" {
		return true
	}
	// Origin like http://localhost:8080 — compare host part.
	originHost := strings.TrimPrefix(origin, "http://")
	originHost = strings.TrimPrefix(originHost, "https://")
	originHost = strings.Split(originHost, "/")[0]
	return strings.EqualFold(originHost, host)
}

// serveStatic serves files from WebRoot. Never serves files outside WebRoot.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		r.URL.Path = "/index.html"
	}
	// Clean the path and ensure it stays inside WebRoot.
	path := filepath.Clean("/" + r.URL.Path)
	full := filepath.Join(s.WebRoot, strings.TrimPrefix(path, "/"))
	if !strings.HasPrefix(full, filepath.Clean(s.WebRoot)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fi, err := os.Stat(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if fi.IsDir() {
		full = filepath.Join(full, "index.html")
		if _, err := os.Stat(full); err != nil {
			http.NotFound(w, r)
			return
		}
		fi, err = os.Stat(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", contentType(full))
	if s.NoCache {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

// writeJSON writes a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.Encode(v)
}

// writeError writes a JSON error response.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

// statusFor maps internal errors to HTTP status codes.
func statusFor(err error) int {
	if err == nil {
		return http.StatusOK
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found") || strings.Contains(msg, "no such file"):
		return http.StatusNotFound
	case strings.Contains(msg, "locked"):
		return http.StatusConflict
	case strings.Contains(msg, "insufficient") || strings.Contains(msg, "forbidden"):
		return http.StatusForbidden
	case strings.Contains(msg, "required") || strings.Contains(msg, "validation") || strings.Contains(msg, "invalid"):
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

func contentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".ico":
		return "image/x-icon"
	default:
		return "application/octet-stream"
	}
}
