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
	if code, _ := postAs(t, srv.URL+"/api/documents", `{"id":"temp-doc","title":"T","content":"# v1","status":"draft"}`, "editor.alice"); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}

	// PUT temp
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/temp-doc/temp",
		strings.NewReader(`{"content":"scratch v1","user":"alice"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Dev-User", "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT temp: code=%d", resp.StatusCode)
	}

	// GET temp returns content
	resp2, _ := getDefault(t, srv.URL+"/api/documents/temp-doc/temp")
	var tempOut map[string]any
	json.NewDecoder(resp2.Body).Decode(&tempOut)
	resp2.Body.Close()
	if tempOut["content"] != "scratch v1" {
		t.Fatalf("temp content = %v", tempOut)
	}

	// GET document reports temp=true
	resp3, _ := getDefault(t, srv.URL+"/api/documents/temp-doc")
	var doc map[string]any
	json.NewDecoder(resp3.Body).Decode(&doc)
	resp3.Body.Close()
	if doc["temp"] != true {
		t.Fatalf("doc.temp = %v", doc["temp"])
	}

	// DELETE temp purges
	req2, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/documents/temp-doc/temp", nil)
	req2.Header.Set("X-Dev-User", "editor.alice")
	resp4, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK {
		t.Fatalf("DELETE temp: code=%d", resp4.StatusCode)
	}

	resp5, _ := getDefault(t, srv.URL+"/api/documents/temp-doc/temp")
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
	if code, _ := postAs(t, srv.URL+"/api/documents", `{"id":"lock-state-doc","title":"L","content":"x","status":"draft"}`, "editor.alice"); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}

	// acquire lock
	resp2, _ := postAs(t, srv.URL+"/api/documents/lock-state-doc/lock", `{}`, "editor.alice")
	_ = resp2

	// getDocument should report lockedBy
	resp3, _ := getDefault(t, srv.URL+"/api/documents/lock-state-doc")
	var doc map[string]any
	json.NewDecoder(resp3.Body).Decode(&doc)
	resp3.Body.Close()
	lockedBy, hasLock := doc["lockedBy"]
	if !hasLock || lockedBy == "" {
		t.Fatalf("expected lockedBy in doc, got %v (%v)", doc, hasLock)
	}
}
