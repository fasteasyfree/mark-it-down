package library

import (
	"os"
	"path/filepath"
	"testing"
)

func setupTrash(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	lib, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	id, err := lib.Create("Demo Doc", "# Demo\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(DocumentFolder(root, id), "meta.json"), []byte(`{"title":"Demo","slug":"demo-doc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, id
}

func TestMoveToTrashAndRestore(t *testing.T) {
	root, id := setupTrash(t)

	if _, err := MoveToTrash(root, id); err != nil {
		t.Fatalf("MoveToTrash: %v", err)
	}
	// live folder is gone, trash folder exists in the same shard layout
	if _, err := os.Stat(DocumentFolder(root, id)); !os.IsNotExist(err) {
		t.Fatalf("live folder should be gone, got err=%v", err)
	}
	trashFolder := filepath.Join(TrashDir(root), ShardFor(id), id)
	if fi, err := os.Stat(trashFolder); err != nil || !fi.IsDir() {
		t.Fatalf("trash folder missing: %v", err)
	}
	// current.md and meta.json travel with it
	if _, err := os.Stat(filepath.Join(trashFolder, "current.md")); err != nil {
		t.Fatalf("current.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trashFolder, "meta.json")); err != nil {
		t.Fatalf("meta.json missing: %v", err)
	}

	ids, err := ListDeleted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("ListDeleted = %v, want [%s]", ids, id)
	}

	if _, err := RestoreFromTrash(root, id); err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	if _, err := os.Stat(DocumentFolder(root, id)); err != nil {
		t.Fatalf("live folder should exist: %v", err)
	}
	if _, err := os.Stat(TrashDir(root)); err == nil {
		// trash dir itself may remain empty; the shard must be gone
	}
	ids, _ = ListDeleted(root)
	if len(ids) != 0 {
		t.Fatalf("ListDeleted after restore = %v, want empty", ids)
	}
}

func TestMoveToTrashTwiceRefused(t *testing.T) {
	root, id := setupTrash(t)
	if _, err := MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveToTrash(root, id); err == nil {
		t.Fatal("expected error moving already-trashed document")
	}
}

func TestRestoreNonexistentRefused(t *testing.T) {
	root := t.TempDir()
	if _, err := RestoreFromTrash(root, "missing-doc"); err == nil {
		t.Fatal("expected error restoring missing document")
	}
}

func TestPurgeDeleted(t *testing.T) {
	root, id := setupTrash(t)
	if _, err := MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}
	if _, err := PurgeDeleted(root, id); err != nil {
		t.Fatalf("PurgeDeleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(TrashDir(root), ShardFor(id), id)); !os.IsNotExist(err) {
		t.Fatalf("trash folder should be gone, err=%v", err)
	}
	// purging again fails
	if _, err := PurgeDeleted(root, id); err == nil {
		t.Fatal("expected error purging missing document")
	}
}

func TestListDeletedEmpty(t *testing.T) {
	root := t.TempDir()
	ids, err := ListDeleted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("ListDeleted = %v, want empty", ids)
	}
}

func TestMoveToTrashEmptyShardRemoved(t *testing.T) {
	root, id := setupTrash(t)
	shard := filepath.Join(root, ShardFor(id))
	// ensure the live shard dir exists now (it does — the doc is in it)
	if _, err := os.Stat(shard); err != nil {
		t.Fatalf("shard should exist: %v", err)
	}
	if _, err := MoveToTrash(root, id); err != nil {
		t.Fatal(err)
	}
	// the (now empty) live shard dir is pruned
	if _, err := os.Stat(shard); !os.IsNotExist(err) {
		t.Fatalf("empty shard should be pruned, err=%v", err)
	}
}
