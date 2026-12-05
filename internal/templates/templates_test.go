package templates

import (
	"os"
	"path/filepath"
	"strings"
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

func TestSnippetFor(t *testing.T) {
	// headings stripped, markdown emphasis/links removed, whitespace collapsed
	got := snippetFor("# Meeting notes\n\nDraft **notes** template with a [link](https://example.com) inside.\n\nSecond paragraph.")
	if got == "" {
		t.Fatal("empty snippet")
	}
	if strings.Contains(got, "#") || strings.Contains(got, "**") || strings.Contains(got, "https://") {
		t.Fatalf("snippet still contains markdown: %q", got)
	}
	if !strings.Contains(got, "Meeting notes") {
		t.Fatalf("snippet missing content: %q", got)
	}
	// truncation
	long := strings.Repeat("word ", 60)
	if got := snippetFor("intro\n\n" + long); len(got) > 200 {
		t.Fatalf("snippet too long: %d", len(got))
	}
	// empty
	if got := snippetFor("\n\n  \n"); got != "" {
		t.Fatalf("empty input: got %q", got)
	}
}

func TestListIncludesSnippetAndModTime(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("# Notes\n\nBody line.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("len = %d", len(out))
	}
	if out[0].Snippet == "" {
		t.Fatal("expected snippet")
	}
	if out[0].ModTime == "" {
		t.Fatal("expected mod time")
	}
}

func TestCreateGeneratesNameAndRejectsDuplicates(t *testing.T) {
	dir := t.TempDir()
	name, err := Create(dir, "", "# New template\n")
	if err != nil {
		t.Fatal(err)
	}
	if name != "untitled-1.md" {
		t.Fatalf("name = %q", name)
	}
	if _, err := os.Stat(filepath.Join(dir, "untitled-1.md")); err != nil {
		t.Fatal("file not created")
	}
	// second create picks the next free name
	name2, err := Create(dir, "", "# Second\n")
	if err != nil {
		t.Fatal(err)
	}
	if name2 != "untitled-2.md" {
		t.Fatalf("name = %q", name2)
	}
	// existing name rejected
	if _, err := Create(dir, "untitled-1.md", "# x\n"); err == nil {
		t.Fatal("expected error for existing name")
	}
	// empty content rejected
	if _, err := Create(dir, "", "  \n"); err == nil {
		t.Fatal("expected error for empty content")
	}
	// invalid name rejected
	if _, err := Create(dir, "../evil.md", "# x\n"); err == nil {
		t.Fatal("expected error for invalid name")
	}
}

func TestPrefixReadsSidecarMeta(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// no sidecar → empty
	if got := Prefix(dir, "notes.md"); got != "" {
		t.Fatalf("got %q", got)
	}
	// sidecar with prefix
	if err := os.WriteFile(filepath.Join(dir, "notes.md.meta.json"), []byte(`{"prefix":"System Process"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Prefix(dir, "notes.md"); got != "System Process" {
		t.Fatalf("got %q", got)
	}
	// corrupt sidecar → empty, not an error
	if err := os.WriteFile(filepath.Join(dir, "notes.md.meta.json"), []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Prefix(dir, "notes.md"); got != "" {
		t.Fatalf("got %q", got)
	}
	// invalid name → empty
	if got := Prefix(dir, "../evil.md"); got != "" {
		t.Fatalf("got %q", got)
	}
}
