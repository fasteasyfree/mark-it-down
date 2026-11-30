package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestStaticIndex(t *testing.T) {
	web := t.TempDir()
	os.WriteFile(filepath.Join(web, "index.html"), []byte("<html>hi</html>"), 0o644)
	s := New(web, nil)
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	if rec.Body.String() != "<html>hi</html>" {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestStaticCSS(t *testing.T) {
	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "css"), 0o755)
	os.WriteFile(filepath.Join(web, "css", "app.css"), []byte("body{}"), 0o644)
	s := New(web, nil)
	req := httptest.NewRequest("GET", "/css/app.css", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestStaticNotFound(t *testing.T) {
	web := t.TempDir()
	s := New(web, nil)
	req := httptest.NewRequest("GET", "/nope.txt", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestStaticPathTraversal(t *testing.T) {
	web := t.TempDir()
	os.WriteFile(filepath.Join(t.TempDir(), "secret.txt"), []byte("secret"), 0o644)
	s := New(web, nil)
	req := httptest.NewRequest("GET", "/../secret.txt", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	// The server may redirect to a cleaned path; only 200 (serving the secret) is unacceptable.
	if rec.Code == http.StatusOK {
		t.Fatalf("served path traversal file: %q", rec.Body.String())
	}
}

func TestAPIMounted(t *testing.T) {
	web := t.TempDir()
	s := New(web, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		w.Write([]byte("api"))
	}))
	req := httptest.NewRequest("GET", "/api/test", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestOriginCheck(t *testing.T) {
	web := t.TempDir()
	os.WriteFile(filepath.Join(web, "index.html"), []byte("x"), 0o644)
	s := New(web, nil)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "localhost:8080"
	req.Header.Set("Origin", "http://evil.com")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d", rec.Code)
	}
}
