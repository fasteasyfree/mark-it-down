package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
)

func writeTrashedDoc(t *testing.T, root, id, deletedAt string) {
	t.Helper()
	lib, err := library.New(root)
	if err != nil {
		t.Fatal(err)
	}
	id, err = lib.Create(id, "# Doc\n")
	if err != nil {
		t.Fatal(err)
	}
	// move into trash and stamp the deletion time
	folder, err := library.ResolveExisting(root, id)
	if err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(folder, "meta.json")
	meta := map[string]any{
		"title":     "Doc",
		"slug":      id,
		"tags":      []string{},
		"createdAt": "2026-01-01T00:00:00Z",
		"updatedAt": "2026-01-01T00:00:00Z",
		"createdBy": "api",
		"updatedBy": "api",
		"deletedAt": deletedAt,
	}
	data, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(metaPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := library.MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}
}

func TestDeletedPurgeDeletesExpiredOnly(t *testing.T) {
	root := t.TempDir()
	lib, err := library.New(root)
	if err != nil {
		t.Fatal(err)
	}

	old := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	recent := time.Now().UTC().Add(-5 * 24 * time.Hour).Format(time.RFC3339)

	writeTrashedDoc(t, root, "old-doc", old)
	writeTrashedDoc(t, root, "recent-doc", recent)

	live := NewLive(map[string]time.Duration{"deletedPurge": time.Hour}, time.Hour, 14, 30, "")
	j := &DeletedPurge{Library: lib, Live: live}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}

	ids, err := library.ListDeleted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "recent-doc" {
		t.Fatalf("ListDeleted = %v, want [recent-doc]", ids)
	}
}

func TestDeletedPurgeKeepsMissingMetadata(t *testing.T) {
	root := t.TempDir()
	lib, err := library.New(root)
	if err != nil {
		t.Fatal(err)
	}
	// Trash a doc whose meta.json is missing — the folder mtime is fresh,
	// so the retention fallback must keep it.
	id, err := lib.Create("no-meta-doc", "# Doc\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}

	live := NewLive(map[string]time.Duration{"deletedPurge": time.Hour}, time.Hour, 14, 30, "")
	j := &DeletedPurge{Library: lib, Live: live}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	ids, err := library.ListDeleted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 {
		t.Fatalf("ListDeleted = %v, want the doc kept", ids)
	}
}

// When meta.json is unreadable, the purge job falls back to the trash
// folder's mtime as the deletion time.
func TestDeletedPurgeUsesFolderMtimeFallback(t *testing.T) {
	root := t.TempDir()
	lib, err := library.New(root)
	if err != nil {
		t.Fatal(err)
	}
	id, err := lib.Create("stale-meta-doc", "# Doc\n")
	if err != nil {
		t.Fatal(err)
	}
	folder, err := library.ResolveExisting(root, id)
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the sidecar so deletedAt cannot be read.
	if err := os.WriteFile(filepath.Join(folder, "meta.json"), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := library.MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}
	trashFolder, err := library.ResolveTrashExisting(root, id)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(trashFolder, old, old); err != nil {
		t.Fatal(err)
	}

	live := NewLive(map[string]time.Duration{"deletedPurge": time.Hour}, time.Hour, 14, 30, "")
	j := &DeletedPurge{Library: lib, Live: live}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	ids, err := library.ListDeleted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("ListDeleted = %v, want the doc purged via mtime fallback", ids)
	}
}
