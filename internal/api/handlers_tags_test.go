package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/tags"
)

func newTagsServer(t *testing.T, mandatory []string) (*httptest.Server, *library.Library) {
	t.Helper()
	lib, err := library.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := tags.New()
	if err := reg.SetMandatory(mandatory); err != nil {
		t.Fatal(err)
	}
	metaSvc := &MetaService{PreApprovedTags: []string{}, TagsPolicy: "open"}
	h := NewHandlers(Deps{
		Library:  lib,
		Meta:     metaSvc,
		Accounts: []auth.DevAccount{{Username: "admin.cara", Role: "admin"}},
		Tags:     reg,
	})
	mux := http.NewServeMux()
	mux.Handle("/api/", auth.DevMiddleware([]auth.DevAccount{
		{Username: "admin.cara", Role: "admin"},
	}, http.HandlerFunc(h.Handle)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, lib
}

func TestListTagsEndpoint(t *testing.T) {
	srv, _ := newTagsServer(t, []string{"on-call"})
	resp, err := http.Get(srv.URL + "/api/tags")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	mandatory, ok := out["mandatoryTags"].([]any)
	if !ok || len(mandatory) != 1 || mandatory[0] != "on-call" {
		t.Fatalf("mandatoryTags = %v", out["mandatoryTags"])
	}
	if _, ok := out["existingTags"]; !ok {
		t.Errorf("existingTags missing: %v", out)
	}
}

func TestMandatoryTagsBlockCommit(t *testing.T) {
	srv, lib := newTagsServer(t, []string{"required-tag"})
	// create a doc (no tags) — allowed
	body := `{"id":"mandatory-doc","title":"Doc","content":"# Hello"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("create failed: %d", resp.StatusCode)
	}
	// commit content — must be rejected for missing mandatory tag
	body = `{"content":"# Hello again","comment":"updated"}`
	req, _ = http.NewRequest("PUT", srv.URL+"/api/documents/mandatory-doc", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for missing mandatory tag, got %d", resp.StatusCode)
	}
	_ = lib
}

func TestMandatoryTagsBlockTagUpdate(t *testing.T) {
	srv, _ := newTagsServer(t, []string{"required-tag"})
	body := `{"id":"mandatory-patch","title":"Doc","content":"# Hello"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	// set tags to a tag that is missing the mandatory one
	body = `{"tags":["some-tag"]}`
	req, _ = http.NewRequest("PATCH", srv.URL+"/api/documents/mandatory-patch", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for missing mandatory tag, got %d", resp.StatusCode)
	}
	// now include the mandatory tag
	body = `{"tags":["some-tag","required-tag"]}`
	req, _ = http.NewRequest("PATCH", srv.URL+"/api/documents/mandatory-patch", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 with mandatory tag present, got %d", resp.StatusCode)
	}
}

var _ = fmt.Sprintf
