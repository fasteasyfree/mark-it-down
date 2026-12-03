package templates

import (
	"os"
	"path/filepath"
	"testing"
)

func setup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.md"), []byte("# Notes\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b-meeting.md"), []byte("# Meeting\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("nope"), 0o644)
	os.MkdirAll(filepath.Join(dir, "sub.md"), 0o755)
	return dir
}

func TestList(t *testing.T) {
	dir := setup(t)
	got, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d templates: %v", len(got), got)
	}
	if got[0].Name != "b-meeting.md" || got[1].Name != "notes.md" {
		t.Errorf("unexpected order: %v", got)
	}
	if got[0].Label != "b-meeting" {
		t.Errorf("label = %s", got[0].Label)
	}
}

func TestListMissingDir(t *testing.T) {
	got, err := List(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("expected no templates, got %v", got)
	}
}

func TestLoad(t *testing.T) {
	dir := setup(t)
	body, err := Load(dir, "notes.md")
	if err != nil {
		t.Fatal(err)
	}
	if body != "# Notes\n" {
		t.Errorf("body = %q", body)
	}
}

func TestLoadRejectsTraversal(t *testing.T) {
	dir := setup(t)
	for _, name := range []string{"../x.md", "a/b.md", "b.txt", "", "notes"} {
		if _, err := Load(dir, name); err == nil {
			t.Errorf("expected error for %q", name)
		}
	}
}

func TestResolveMissing(t *testing.T) {
	dir := setup(t)
	if _, err := Resolve(dir, "missing.md"); err == nil {
		t.Error("expected error for missing template")
	}
}
