package api

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

func TestCommitRejectedWhileCheckedOutByOther(t *testing.T) {
	srv, _, lm := newTestServer(t)
	seedDoc(t, srv, "lock-doc")

	// alice checks out
	if code, out := postAs(t, srv.URL+"/api/documents/lock-doc/lock", `{}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("acquire: %d %v", code, out)
	}
	// bob (editor) tries to commit → 409
	code, out := putAs(t, srv.URL+"/api/documents/lock-doc", `{"content":"# bob","comment":"x"}`, "editor.bob2")
	if code != http.StatusUnauthorized {
		t.Fatalf("bob unknown account should 401, got %d", code)
	}
	_ = out

	// A second known editor is needed: use the lock manager directly to
	// simulate another holder.
	lm.Reset()
	lm.InjectForTesting("lock-doc", &locks.Lock{
		LockedBy:      "editor.bob",
		LockedAt:      time.Now().UTC().Add(-time.Minute),
		LockExpiresAt: time.Now().UTC().Add(29 * time.Minute),
	})
	if code, _ := putAs(t, srv.URL+"/api/documents/lock-doc", `{"content":"# stolen","comment":"x"}`, "editor.alice"); code != http.StatusConflict {
		t.Fatalf("commit as non-holder: code=%d, want 409", code)
	}
	// The holder can commit.
	if code, _ := putAs(t, srv.URL+"/api/documents/lock-doc", `{"content":"# mine","comment":"x"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("holder commit: code=%d, want 200", code)
	}
}

func TestCommitAllowedAfterRelease(t *testing.T) {
	srv, _, lm := newTestServer(t)
	seedDoc(t, srv, "rel-doc")
	lm.InjectForTesting("rel-doc", &locks.Lock{
		LockedBy:      "editor.alice",
		LockedAt:      time.Now().UTC().Add(-time.Minute),
		LockExpiresAt: time.Now().UTC().Add(29 * time.Minute),
	})
	if code, _ := putAs(t, srv.URL+"/api/documents/rel-doc", `{"content":"# x","comment":"x"}`, "editor.bob"); code != http.StatusConflict {
		t.Fatalf("non-holder: %d", code)
	}
	// Release the lock via the API (as the holder).
	if code, out := postAs(t, srv.URL+"/api/documents/rel-doc/lock/unlock", `{}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("release: %d %v", code, out)
	}
	if code, _ := putAs(t, srv.URL+"/api/documents/rel-doc", `{"content":"# free","comment":"x"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("commit after release: %d", code)
	}
}

func TestCommitAllowedAfterLockExpired(t *testing.T) {
	srv, _, lm := newTestServer(t)
	seedDoc(t, srv, "exp-doc")
	lm.InjectForTesting("exp-doc", &locks.Lock{
		LockedBy:      "editor.alice",
		LockedAt:      time.Now().UTC().Add(-time.Hour),
		LockExpiresAt: time.Now().UTC().Add(-30 * time.Minute), // already expired
	})
	if code, out := putAs(t, srv.URL+"/api/documents/exp-doc", `{"content":"# free","comment":"x"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("commit under expired lock: code=%d out=%v, want 200", code, out)
	}
}

func TestTempAndRestoreEnforceLocks(t *testing.T) {
	srv, _, lm := newTestServer(t)
	seedDoc(t, srv, "tr-doc")
	// commit once so there is a version to restore
	if code, out := putAs(t, srv.URL+"/api/documents/tr-doc", `{"content":"# v2","comment":"c"}`, "editor.alice"); code != http.StatusOK {
		t.Fatalf("commit: %d %v", code, out)
	}
	code, hist := getAs(t, srv.URL+"/api/documents/tr-doc/history", "viewer.bob")
	if code != http.StatusOK {
		t.Fatalf("history: %d", code)
	}
	entries := hist["history"].([]any)
	ts := entries[0].(map[string]any)["timestamp"].(string)

	lm.InjectForTesting("tr-doc", &locks.Lock{
		LockedBy:      "editor.alice",
		LockedAt:      time.Now().UTC().Add(-time.Minute),
		LockExpiresAt: time.Now().UTC().Add(29 * time.Minute),
	})
	// temp write by non-holder → 409
	if code, _ := putAs(t, srv.URL+"/api/documents/tr-doc/temp", `{"content":"sneaky"}`, "editor.bob"); code != http.StatusConflict {
		t.Fatalf("temp write non-holder: %d", code)
	}
	// temp purge by non-holder → 409
	if code, _ := rawCall(t, http.MethodDelete, srv.URL+"/api/documents/tr-doc/temp", "editor.bob", "", ""); code != http.StatusConflict {
		t.Fatalf("temp purge non-holder: %d", code)
	}
	// version restore by non-holder → 409
	if code, _ := postAs(t, srv.URL+"/api/documents/tr-doc/history/"+ts+"/restore", `{"comment":"x"}`, "editor.bob"); code != http.StatusConflict {
		t.Fatalf("restore non-holder: %d", code)
	}
}

func TestMetaPatchAllowedWhileLockedByOther(t *testing.T) {
	srv, _, lm := newTestServer(t)
	seedDoc(t, srv, "mp-doc")
	lm.InjectForTesting("mp-doc", &locks.Lock{
		LockedBy:      "editor.alice",
		LockedAt:      time.Now().UTC().Add(-time.Minute),
		LockExpiresAt: time.Now().UTC().Add(29 * time.Minute),
	})
	// Metadata edits stay open (no conflict story for title/tags).
	if code, out := rawCall(t, http.MethodPatch, srv.URL+"/api/documents/mp-doc", "editor.bob", "application/json", `{"title":"Retitled"}`); code != http.StatusOK {
		t.Fatalf("patch while locked: %d %v", code, out)
	}
}

// Attribution: create, commit, restore and temp all record the calling
// account — never a hardcoded "api".
func TestAttributionUsesCallerIdentity(t *testing.T) {
	srv, lib, lm := newTestServer(t)
	_ = lm
	// create as alice
	code, out := postAs(t, srv.URL+"/api/documents", `{"id":"attr-doc","title":"A","content":"# v1"}`, "editor.alice")
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}
	_, doc := getAs(t, srv.URL+"/api/documents/attr-doc", "editor.alice")
	if doc["updatedBy"] != "editor.alice" {
		t.Fatalf("create attribution = %v", doc["updatedBy"])
	}
	// commit as bob
	if code, _ := putAs(t, srv.URL+"/api/documents/attr-doc", `{"content":"# v2","comment":"c"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("commit: %d", code)
	}
	code, hist := getAs(t, srv.URL+"/api/documents/attr-doc/history", "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("history: %d", code)
	}
	entries := hist["history"].([]any)
	last := entries[len(entries)-1].(map[string]any)
	if last["author"] != "editor.bob" {
		t.Fatalf("commit author = %v", last["author"])
	}
	// restore as bob → new version authored by bob
	ts := last["timestamp"].(string)
	code, out = postAs(t, srv.URL+"/api/documents/attr-doc/history/"+ts+"/restore", `{"comment":"r"}`, "editor.bob")
	if code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, out)
	}
	newTs := out2version(t, out)
	code, hist = getAs(t, srv.URL+"/api/documents/attr-doc/history", "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("history 2: %d", code)
	}
	entries = hist["history"].([]any)
	last = entries[len(entries)-1].(map[string]any)
	if last["timestamp"] != newTs || last["author"] != "editor.bob" {
		t.Fatalf("restore attribution: %v", last)
	}
	// temp attribution: the temp sidecar records the caller
	if code, _ := putAs(t, srv.URL+"/api/documents/attr-doc/temp", `{"content":"scratch","user":"mallory"}`, "editor.bob"); code != http.StatusOK {
		t.Fatalf("temp: %d", code)
	}
	_, doc = getAs(t, srv.URL+"/api/documents/attr-doc", "editor.alice")
	if doc["temp"] != true {
		t.Fatalf("temp flag: %v", doc)
	}
	// verify the temp sidecar author is bob, not the body-supplied "mallory"
	folder, err := library.ResolveExisting(lib.Root, "attr-doc")
	if err != nil {
		t.Fatal(err)
	}
	tempEntries, err := os.ReadDir(folder + "/temp")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range tempEntries {
		if strings.HasSuffix(e.Name(), ".json") {
			data, _ := os.ReadFile(folder + "/temp/" + e.Name())
			if strings.Contains(string(data), "editor.bob") && !strings.Contains(string(data), "mallory") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("temp attribution missing")
	}
}

func out2version(t *testing.T, out map[string]any) string {
	t.Helper()
	if v, ok := out["version"].(string); ok {
		return v
	}
	t.Fatalf("no version in %v", out)
	return ""
}

// --- Round 2 review item 6/8: unified lock authorisation + persistence ---

// Headerless lock actions are 401; viewers are 403 on all three actions.
func TestLockActionsAuthorisation(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "lockauth")
	folder := docFolder(t, lib, "lockauth")

	for _, action := range []string{"lock", "lock/unlock"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/documents/lockauth/"+action, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("headerless %s: code=%d, want 401", action, resp.StatusCode)
		}
	}
	for _, action := range []string{"lock", "lock/unlock", "lock/confirm"} {
		code, _ := postAs(t, srv.URL+"/api/documents/lockauth/"+action, "{}", "viewer.bob")
		if code != http.StatusForbidden {
			t.Fatalf("viewer %s: code=%d, want 403", action, code)
		}
	}
	_ = folder
}

// Confirm persists the renewed expiry to meta.json (survives restart).
func TestLockConfirmPersistsExpiry(t *testing.T) {
	srv, lib, _ := newTestServer(t)
	seedDoc(t, srv, "conf-doc")
	folder := docFolder(t, lib, "conf-doc")

	if code, _ := postAs(t, srv.URL+"/api/documents/conf-doc/lock", "{}", "editor.alice"); code != http.StatusOK {
		t.Fatalf("acquire: %d", code)
	}
	time.Sleep(1100 * time.Millisecond) // make the renewal observable
	code, out := postAs(t, srv.URL+"/api/documents/conf-doc/lock/confirm", "{}", "editor.alice")
	if code != http.StatusOK {
		t.Fatalf("confirm: %d out=%v", code, out)
	}
	meta, err := metadata.LoadTolerant(folder)
	if err != nil {
		t.Fatal(err)
	}
	if meta.LockedBy != "editor.alice" || meta.LockExpiresAt == nil {
		t.Fatalf("lock fields not persisted: %+v", meta)
	}
	// expiry must be roughly TTL away (persisted), not the original acquire time
	if time.Until(*meta.LockExpiresAt) < 10*time.Minute {
		t.Fatalf("persisted expiry too soon: %v", meta.LockExpiresAt)
	}
}
