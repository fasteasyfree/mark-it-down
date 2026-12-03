package supplementary

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadKeepsOriginalName(t *testing.T) {
	dir := t.TempDir()
	name, size, err := Upload(dir, strings.NewReader("hello world"), "notes.txt", DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if name != "notes.txt" {
		t.Errorf("name = %s, want notes.txt", name)
	}
	if size != 11 {
		t.Errorf("size = %d", size)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Errorf("file not written: %v", err)
	}
}

func TestUploadSanitizesUnsafeName(t *testing.T) {
	dir := t.TempDir()
	name, _, err := Upload(dir, strings.NewReader("data"), "../evil name!.txt", DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	// Path traversal must be stripped; unsafe chars become underscores.
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		t.Errorf("name contains path traversal: %s", name)
	}
	if strings.ContainsAny(name, " !") {
		t.Errorf("name not sanitized: %s", name)
	}
}

func TestUploadDedupes(t *testing.T) {
	dir := t.TempDir()
	first, _, err := Upload(dir, strings.NewReader("a"), "data.csv", DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := Upload(dir, strings.NewReader("b"), "data.csv", DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("duplicate name %s", second)
	}
	if !strings.HasSuffix(second, ".csv") {
		t.Errorf("dedupe kept the extension: %s", second)
	}
}

func TestUploadRejectsEmptyAndLarge(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Upload(dir, strings.NewReader(""), "empty.txt", DefaultMaxBytes); err == nil {
		t.Error("expected error for empty file")
	}
	if _, _, err := Upload(dir, strings.NewReader(strings.Repeat("x", 2048)), "big.bin", 1024); err == nil {
		t.Error("expected error for oversized file")
	}
}

func TestUploadRejectsOversizedConfigurable(t *testing.T) {
	dir := t.TempDir()
	// 1 MiB limit, small file: rejected with a readable message
	if _, _, err := Upload(dir, strings.NewReader(strings.Repeat("x", 2*1024*1024)), "big.bin", 1024*1024); err == nil {
		t.Error("expected error for oversized file")
	}
}

func TestListRefsCleanup(t *testing.T) {
	dir := t.TempDir()
	name, size, err := Upload(dir, strings.NewReader("hello world"), "notes.txt", DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if size != 11 {
		t.Errorf("size = %d", size)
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
	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Errorf("file still present")
	}
}

func TestCleanupAcrossHistoricalVersions(t *testing.T) {
	dir := t.TempDir()
	name, _, err := Upload(dir, strings.NewReader("data"), "data.csv", DefaultMaxBytes)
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

func TestReadFileNameValidation(t *testing.T) {
	dir := t.TempDir()
	name, _, err := Upload(dir, strings.NewReader("content"), "ok.txt", DefaultMaxBytes)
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
