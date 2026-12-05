package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark-it-down/mark-it-down/internal/auth"
)

func TestUpdateDocumentCommit(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create
	if code, _ := postAs(t, srv.URL+"/api/documents", `{"id":"commit-doc","title":"C","content":"# v1","status":"draft"}`, "editor.alice"); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	id := "commit-doc"

	// commit via PUT
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/"+id,
		strings.NewReader(`{"content":"# v2","comment":"update","status":"published"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("commit: code=%d out=%v", resp.StatusCode, out)
	}

	// get body reflects new content
	resp2, _ := getDefault(t, srv.URL+"/api/documents/"+id)
	var got map[string]any
	json.NewDecoder(resp2.Body).Decode(&got)
	resp2.Body.Close()
	if got["body"] != "# v2" {
		t.Fatalf("body = %v", got["body"])
	}

	// history has one version
	resp3, _ := getDefault(t, srv.URL+"/api/documents/"+id+"/history")
	var hist map[string]any
	json.NewDecoder(resp3.Body).Decode(&hist)
	resp3.Body.Close()
	versions := hist["history"].([]any)
	if len(versions) != 1 {
		t.Fatalf("history = %v", versions)
	}
}

func TestRestoreEndpoint(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// create + commit once
	if code, _ := postAs(t, srv.URL+"/api/documents", `{"id":"restore-doc","title":"R","content":"# v1","status":"draft"}`, "editor.alice"); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/documents/restore-doc",
		strings.NewReader(`{"content":"# v2","comment":"commit"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var commitResp map[string]any
	json.NewDecoder(resp.Body).Decode(&commitResp)
	resp.Body.Close()
	if commitResp["version"] == nil {
		t.Fatalf("no version in commit response: %v", commitResp)
	}
	ts := commitResp["version"].(string)

	// restore that version
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/documents/restore-doc/history/"+ts+"/restore",
		strings.NewReader(`{"comment":"restore"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err = http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore: code=%d", resp.StatusCode)
	}
}

func TestAdminStubsRemoved(t *testing.T) {
	srv, _, _ := newTestServer(t)
	if code, _ := getAs(t, srv.URL+"/api/admin/locks", "admin.cara"); code != http.StatusNotFound {
		t.Fatalf("locks stub: %d, want 404", code)
	}
	if code, _ := getAs(t, srv.URL+"/api/admin/jobs", "admin.cara"); code != http.StatusNotFound {
		t.Fatalf("jobs stub: %d, want 404", code)
	}
}

var _ = httptest.NewServer
