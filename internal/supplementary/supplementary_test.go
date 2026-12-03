package supplementary

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadListRefsCleanup(t *testing.T) {
	dir := t.TempDir()
	// a text file
	name, size, err := Upload(dir, strings.NewReader("hello world"), "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if size != 11 {
		t.Errorf("size = %d", size)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Errorf("file not written: %v", err)
	}

	list, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != name {
		t.Fatalf("list = %+v", list)
	}

	body := "# Doc\n\nSee [notes](supplementary/" + name + ")\n"
	refs := Refs(body)
	if !refs[name] {
		t.Errorf("refs = %v", refs)
	}

	// Cleanup across bodies: delete unreferenced files
	deleted, err := Cleanup(dir, []string{body})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Errorf("referenced file was deleted: %v", deleted)
	}
	// Now simulate a different body that no longer references it
	deleted, err = Cleanup(dir, []string{"# empty body"})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != name {
		t.Errorf("deleted = %v", deleted)
	}
	// and the file is gone
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Errorf("file still present")
	}
}

func TestCleanupAcrossHistoricalVersions(t *testing.T) {
	dir := t.TempDir()
	name, _, err := Upload(dir, strings.NewReader("data"), "data.csv")
	if err != nil {
		t.Fatal(err)
	}
	// historical version still references it
	deleted, err := Cleanup(dir, []string{"# empty", "see [x](supplementary/" + name + ")"})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Errorf("deleted = %v", deleted)
	}
}

func TestUploadRejectsEmptyAndLarge(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Upload(dir, strings.NewReader(""), "empty.txt"); err == nil {
		t.Error("expected error for empty file")
	}
	if _, _, err := Upload(dir, strings.NewReader(strings.Repeat("x", MaxBytes+1)), "big.bin"); err == nil {
		t.Error("expected error for oversized file")
	}
}

func TestReadFileNameValidation(t *testing.T) {
	dir := t.TempDir()
	name, _, err := Upload(dir, strings.NewReader("content"), "ok.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(dir, name); err != nil {
		t.Errorf("valid name rejected: %v", err)
	}
	if _, err := ReadFile(dir, "../etc/passwd"); err == nil {
		t.Error("path traversal accepted")
	}
	if _, err := ReadFile(dir, "a/b.txt"); err == nil {
		t.Error("slash accepted")
	}
}
