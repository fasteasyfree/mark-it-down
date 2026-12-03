package tags

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSystemFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tags.txt")
	content := `# system tags
on-call
helpdesk
on-call

"quoted tag"
bad/path
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New()
	if err := r.LoadSystemFile(path); err != nil {
		t.Fatal(err)
	}
	got := r.SystemTags()
	want := []string{"on-call", "helpdesk", "quoted-tag"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestMissingMandatory(t *testing.T) {
	r := New()
	if err := r.SetMandatory([]string{"on-call", "helpdesk"}); err != nil {
		t.Fatal(err)
	}
	missing := r.MissingMandatory([]string{"on-call"})
	if len(missing) != 1 || missing[0] != "helpdesk" {
		t.Fatalf("missing = %v", missing)
	}
	if got := r.MissingMandatory([]string{"on-call", "helpdesk"}); len(got) != 0 {
		t.Fatalf("missing = %v", got)
	}
}

func TestSuggestions(t *testing.T) {
	r := New()
	r.SetSystem([]string{"markdown", "main", "on-call"})
	r.SetMandatory([]string{"on-call"})
	got := r.Suggestions("ma", [][]string{{"markdown", "extra"}}, []string{}, 8)
	want := map[string]bool{"markdown": true, "main": true}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, tag := range got {
		if !want[tag] {
			t.Errorf("unexpected suggestion %q", tag)
		}
	}
	// already-chosen tags are excluded
	got = r.Suggestions("ma", [][]string{{"markdown"}}, []string{"markdown"}, 8)
	for _, tag := range got {
		if tag == "markdown" {
			t.Errorf("chosen tag %q should be excluded", tag)
		}
	}
	// empty prefix yields no suggestions
	if got := r.Suggestions("", nil, nil, 8); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestExistingTagsUnion(t *testing.T) {
	r := New()
	r.SetSystem([]string{"on-call"})
	r.SetMandatory([]string{"required-tag"})
	got := r.ExistingTags([][]string{{"a", "b"}, {"b", "c"}})
	want := map[string]bool{"on-call": true, "required-tag": true, "a": true, "b": true, "c": true}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for _, tag := range got {
		if !want[tag] {
			t.Errorf("unexpected tag %q", tag)
		}
	}
}

func TestSystemTagsFileMissingIsNotAnError(t *testing.T) {
	r := New()
	if err := r.LoadSystemFile(filepath.Join(t.TempDir(), "nope.txt")); err != nil {
		t.Fatal(err)
	}
	if len(r.SystemTags()) != 0 {
		t.Errorf("expected no system tags, got %v", r.SystemTags())
	}
}
