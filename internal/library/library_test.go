package library

import (
	"os"
	"path/filepath"
	"testing"
)

func tempLibrary(t *testing.T) (string, *Library) {
	t.Helper()
	root := t.TempDir()
	lib, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, lib
}

func TestCreateAndRead(t *testing.T) {
	_, lib := tempLibrary(t)
	id, err := lib.Create("First Doc", "# Hello\n")
	if err != nil {
		t.Fatal(err)
	}
	if id != "first-doc" {
		t.Fatalf("id = %q", id)
	}
	got, err := lib.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if got != "# Hello\n" {
		t.Fatalf("content = %q", got)
	}
	// directories exist
	folder := DocumentFolder(lib.Root, id)
	for _, sub := range []string{"history", "temp", "images"} {
		if _, err := os.Stat(filepath.Join(folder, sub)); err != nil {
			t.Fatalf("missing %s: %v", sub, err)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "current.md")); err != nil {
		t.Fatal("missing current.md")
	}
}

func TestCreateIdempotent(t *testing.T) {
	_, lib := tempLibrary(t)
	id, err := lib.Create("doc", "v1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = lib.Create(id, "v2")
	if err == nil {
		t.Fatal("expected error for re-create")
	}
}

func TestCreateEmptyID(t *testing.T) {
	_, lib := tempLibrary(t)
	if _, err := lib.Create("", "x"); err == nil {
		t.Fatal("expected error for empty ID")
	}
}

func TestUpdate(t *testing.T) {
	_, lib := tempLibrary(t)
	id, _ := lib.Create("doc", "old")
	if _, err := lib.Update(id, "new"); err != nil {
		t.Fatal(err)
	}
	got, _ := lib.Read(id)
	if got != "new" {
		t.Fatalf("content = %q", got)
	}
}

func TestDelete(t *testing.T) {
	root, lib := tempLibrary(t)
	id, _ := lib.Create("doc", "x")
	if _, err := lib.Delete(id); err != nil {
		t.Fatal(err)
	}
	// gone
	folder := DocumentFolder(root, id)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("expected folder gone, err=%v", err)
	}
	// shard dir also pruned
	shard := filepath.Join(root, ShardFor(id))
	if _, err := os.Stat(shard); !os.IsNotExist(err) {
		t.Fatalf("expected shard pruned, err=%v", err)
	}
}

func TestDeleteMissing(t *testing.T) {
	_, lib := tempLibrary(t)
	if _, err := lib.Delete("nope"); err == nil {
		t.Fatal("expected error for delete of missing doc")
	}
}

func TestList(t *testing.T) {
	root, lib := tempLibrary(t)
	lib.Create("alpha", "a")
	lib.Create("beta", "b")
	// legacy flat doc
	flat := FlatDocumentFolder(root, "legacy-one")
	os.MkdirAll(flat, 0o755)
	os.WriteFile(filepath.Join(flat, "current.md"), []byte("x"), 0o644)
	got, err := lib.List()
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, id := range got {
		set[id] = true
	}
	for _, want := range []string{"alpha", "beta", "legacy-one"} {
		if !set[want] {
			t.Fatalf("expected %q in %v", want, got)
		}
	}
}

func TestReadMissing(t *testing.T) {
	_, lib := tempLibrary(t)
	if _, err := lib.Read("nope"); err == nil {
		t.Fatal("expected error for missing doc")
	}
}

func TestConcurrencyCreateSameID(t *testing.T) {
	_, lib := tempLibrary(t)
	// Two goroutines racing to create the same ID; exactly one wins.
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := lib.Create("racer", "body")
			done <- err
		}()
	}
	errs := []error{<-done, <-done}
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("expected exactly one success, got %d (errs: %v)", successes, errs)
	}
}
