package metadata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewValid(t *testing.T) {
	m := New("slug", "Title", "domain\\user")
	if err := m.Validate(nil, "open"); err != nil {
		t.Fatal(err)
	}
	if m.Title != "Title" || m.Slug != "slug" {
		t.Fatalf("bad meta: %+v", m)
	}
	if m.CreatedAt.IsZero() || m.UpdatedAt.IsZero() {
		t.Fatal("timestamps not set")
	}
}

func TestValidateMissingTitle(t *testing.T) {
	m := New("slug", "", "u")
	if err := m.Validate(nil, "open"); err == nil {
		t.Fatal("expected error for empty title")
	}
}

func TestTagsPreApprovedPolicy(t *testing.T) {
	m := New("slug", "T", "u")
	m.Tags = []string{"onboarding", "random-tag"}
	if err := m.Validate([]string{"onboarding"}, "pre-approved"); err == nil {
		t.Fatal("expected error for unapproved tag")
	}
	m.Tags = []string{"onboarding"}
	if err := m.Validate([]string{"onboarding"}, "pre-approved"); err != nil {
		t.Fatal(err)
	}
}

func TestTagsOpenPolicy(t *testing.T) {
	m := New("slug", "T", "u")
	m.Tags = []string{"anything", "goes"}
	if err := m.Validate(nil, "open"); err != nil {
		t.Fatal(err)
	}
	if len(m.Tags) != 2 {
		t.Fatalf("tags not normalized: %v", m.Tags)
	}
}

func TestTagsNormalized(t *testing.T) {
	m := New("slug", "T", "u")
	m.Tags = []string{"  Foo  ", "foo", "BAR", ""}
	if err := m.Validate(nil, "open"); err != nil {
		t.Fatal(err)
	}
	if len(m.Tags) != 2 || m.Tags[0] != "bar" || m.Tags[1] != "foo" {
		t.Fatalf("tags normalization failed: %v", m.Tags)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	folder := t.TempDir()
	m := New("slug", "Title", "u")
	m.Tags = []string{"a", "b"}
	if err := m.Validate(nil, "open"); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(folder); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(folder, nil, "open")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Slug != "slug" || loaded.Title != "Title" {
		t.Fatalf("round trip failed: %+v", loaded)
	}
	if len(loaded.Tags) != 2 {
		t.Fatalf("tags: %v", loaded.Tags)
	}
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load(t.TempDir(), nil, "open"); err == nil {
		t.Fatal("expected error for missing meta.json")
	}
}

func TestLoadMalformedJSON(t *testing.T) {
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "meta.json"), []byte("{bad"), 0o644)
	if _, err := Load(folder, nil, "open"); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestLockedStateValidation(t *testing.T) {
	m := New("slug", "T", "u")
	now := time.Now().UTC()
	m.LockedBy = "domain\\user"
	m.LockedAt = &now
	if err := m.Validate(nil, "open"); err == nil {
		t.Fatal("expected error: locked without expiry")
	}
	exp := now.Add(30 * time.Minute)
	m.LockExpiresAt = &exp
	if err := m.Validate(nil, "open"); err != nil {
		t.Fatal(err)
	}
}

func TestApplyUpdated(t *testing.T) {
	m := New("slug", "T", "u")
	before := m.UpdatedAt
	time.Sleep(time.Millisecond)
	m.ApplyUpdated("new-user")
	if m.UpdatedBy != "new-user" {
		t.Fatalf("updatedBy = %q", m.UpdatedBy)
	}
	if !m.UpdatedAt.After(before) {
		t.Fatal("updatedAt not refreshed")
	}
}

func TestLoadEmptyLockFields(t *testing.T) {
	dir := t.TempDir()
	content := `{"title":"T","slug":"test-doc","tags":[],"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z","createdBy":"api","updatedBy":"api","status":"draft","lockedBy":"","lockedAt":"","lockExpiresAt":""}`
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, nil, "open")
	if err != nil {
		t.Fatalf("load with empty lock fields: %v", err)
	}
	if m.LockedBy != "" || m.LockedAt != nil || m.LockExpiresAt != nil {
		t.Fatalf("expected unlocked meta, got %+v", m)
	}
}

func TestLoadHalfBlankedLock(t *testing.T) {
	dir := t.TempDir()
	content := `{"title":"T","slug":"test-doc","tags":[],"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z","createdBy":"api","updatedBy":"api","status":"draft","lockedBy":"admin.cara","lockedAt":"","lockExpiresAt":"2026-12-01T01:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, nil, "open")
	if err != nil {
		t.Fatalf("load with half-blanked lock: %v", err)
	}
	if m.LockedBy != "" {
		t.Fatalf("expected half-blanked lock treated as unlocked, got %+v", m)
	}
}

// Concurrent saves must never corrupt meta.json: each write goes through a
// unique temp file and an atomic rename.
func TestConcurrentSave(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m := New("doc-a", "T", "u")
			if err := m.Save(dir); err != nil {
				errs <- fmt.Errorf("save %d: %w", i, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	m, err := LoadTolerant(dir)
	if err != nil {
		t.Fatalf("final meta unreadable: %v", err)
	}
	if m.Slug != "doc-a" {
		t.Fatalf("final meta slug = %q", m.Slug)
	}
	// no temp litter left behind
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".meta.json.") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}
