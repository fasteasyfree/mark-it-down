package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTempEndpoints(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create doc
	resp, _ := http.Post(srv.URL+"/api/documents", "application/json",
		strings.NewReader(`{"id":"temp-doc","title":"T","content":"# v1","status":"draft"}`))
	resp.Body.Close()

	// PUT temp
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/temp-doc/temp",
		strings.NewReader(`{"content":"scratch v1","user":"alice"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT temp: code=%d", resp.StatusCode)
	}

	// GET temp returns content
	resp2, _ := http.Get(srv.URL + "/api/documents/temp-doc/temp")
	var tempOut map[string]any
	json.NewDecoder(resp2.Body).Decode(&tempOut)
	resp2.Body.Close()
	if tempOut["content"] != "scratch v1" {
		t.Fatalf("temp content = %v", tempOut)
	}

	// GET document reports temp=true
	resp3, _ := http.Get(srv.URL + "/api/documents/temp-doc")
	var doc map[string]any
	json.NewDecoder(resp3.Body).Decode(&doc)
	resp3.Body.Close()
	if doc["temp"] != true {
		t.Fatalf("doc.temp = %v", doc["temp"])
	}

	// DELETE temp purges
	req2, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/documents/temp-doc/temp", nil)
	resp4, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK {
		t.Fatalf("DELETE temp: code=%d", resp4.StatusCode)
	}

	resp5, _ := http.Get(srv.URL + "/api/documents/temp-doc/temp")
	var tempOut2 map[string]any
	json.NewDecoder(resp5.Body).Decode(&tempOut2)
	resp5.Body.Close()
	if tempOut2["content"] != "" {
		t.Fatalf("expected empty temp after purge, got %v", tempOut2)
	}
}

func TestGetDocumentLockState(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create
	resp, _ := http.Post(srv.URL+"/api/documents", "application/json",
		strings.NewReader(`{"id":"lock-state-doc","title":"L","content":"x","status":"draft"}`))
	resp.Body.Close()

	// acquire lock
	resp2, _ := http.Post(srv.URL+"/api/documents/lock-state-doc/lock", "application/json", strings.NewReader(`{}`))
	resp2.Body.Close()

	// getDocument should report lockedBy
	resp3, _ := http.Get(srv.URL + "/api/documents/lock-state-doc")
	var doc map[string]any
	json.NewDecoder(resp3.Body).Decode(&doc)
	resp3.Body.Close()
	lockedBy, hasLock := doc["lockedBy"]
	if !hasLock || lockedBy == "" {
		t.Fatalf("expected lockedBy in doc, got %v (%v)", doc, hasLock)
	}
}
