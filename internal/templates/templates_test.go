package templates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestCreateWithMetaWritesSidecar(t *testing.T) {
	dir := t.TempDir()
	name, err := CreateWithMeta(dir, "playbook.md", "# Playbook\n", "On-Call Playbook", "On-Call", "#f6d6e8")
	if err != nil {
		t.Fatal(err)
	}
	if name != "playbook.md" {
		t.Fatalf("name = %q", name)
	}
	sc := Meta(dir, "playbook.md")
	if sc.Name != "On-Call Playbook" {
		t.Fatalf("name = %q", sc.Name)
	}
	if sc.Prefix != "On-Call" {
		t.Fatalf("prefix = %q", sc.Prefix)
	}
	if sc.Color != "#f6d6e8" {
		t.Fatalf("color = %q", sc.Color)
	}
	// List surfaces all three fields
	list, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].DisplayName != "On-Call Playbook" || list[0].Prefix != "On-Call" || list[0].Color != "#f6d6e8" {
		t.Fatalf("list = %+v", list)
	}
}

func TestCreateWithMetaRejectsBadColor(t *testing.T) {
	dir := t.TempDir()
	if _, err := CreateWithMeta(dir, "x.md", "# x\n", "", "p", "not-a-colour"); err == nil {
		t.Fatal("expected error for invalid colour")
	}
	if _, err := os.Stat(filepath.Join(dir, "x.md")); !os.IsNotExist(err) {
		t.Fatal("template file should not exist after rejected create")
	}
	// valid colours pass
	if _, err := CreateWithMeta(dir, "x.md", "# x\n", "", "", "#ABC09f"); err != nil {
		t.Fatal(err)
	}
	if got := Meta(dir, "x.md").Color; got != "#abc09f" {
		t.Fatalf("color = %q (expected lower-cased)", got)
	}
}

func TestWriteMetaClearsWhenEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "n.md"), []byte("# n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteMeta(dir, "n.md", "", "P", "#123456"); err != nil {
		t.Fatal(err)
	}
	if Meta(dir, "n.md").Color == "" {
		t.Fatal("expected colour to be stored")
	}
	if err := WriteMeta(dir, "n.md", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "n.md.meta.json")); !os.IsNotExist(err) {
		t.Fatal("sidecar should be removed when both values are empty")
	}
	if sc := Meta(dir, "n.md"); sc.Prefix != "" || sc.Color != "" {
		t.Fatalf("meta = %+v", sc)
	}
}

func TestMetaIgnoresInvalidColorInSidecar(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "n.md"), []byte("# n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.md.meta.json"), []byte(`{"prefix":"P","color":"rainbow"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := Meta(dir, "n.md")
	if sc.Prefix != "P" {
		t.Fatalf("prefix = %q", sc.Prefix)
	}
	if sc.Color != "" {
		t.Fatalf("invalid colour should be ignored, got %q", sc.Color)
	}
}

func TestDeleteRemovesTemplateAndSidecar(t *testing.T) {
	dir := t.TempDir()
	if _, err := CreateWithMeta(dir, "gone.md", "# Gone\n", "Gone Template", "G", "#bbf7d0"); err != nil {
		t.Fatal(err)
	}
	if err := Delete(dir, "gone.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.md")); !os.IsNotExist(err) {
		t.Fatal("template file should be gone")
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.md.meta.json")); !os.IsNotExist(err) {
		t.Fatal("sidecar should be gone")
	}
	// deleting again reports not found
	if err := Delete(dir, "gone.md"); err == nil {
		t.Fatal("expected error deleting missing template")
	}
	// template without a sidecar deletes fine too
	if err := os.WriteFile(filepath.Join(dir, "bare.md"), []byte("# bare\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Delete(dir, "bare.md"); err != nil {
		t.Fatal(err)
	}
	// traversal is refused
	if err := Delete(dir, "../evil.md"); err == nil {
		t.Fatal("expected error for traversal")
	}
}

// Truncation must happen on rune boundaries (CJK), producing valid UTF-8.
func TestSnippetForMultibyte(t *testing.T) {
	long := strings.Repeat("日", 300)
	got := snippetFor("intro\n\n" + long)
	if !utf8.ValidString(got) {
		t.Fatalf("snippet not valid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
}
