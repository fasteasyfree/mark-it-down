package library

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

func TestDocumentID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Onboarding Guide", "onboarding-guide"},
		{"  spaces  ", "spaces"},
		{"Café Notes!", "cafe-notes"},
		{"123 docs", "123-docs"},
		{"a", "a"},
		{"___", ""}, // normalizes to empty -> error
		{"é", "e"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := DocumentID(tc.in)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("DocumentID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDocumentIDLeadingSeparator(t *testing.T) {
	// starts with a separator -> normalized IDs must start with letter or digit
	got, err := DocumentID("-42 docs")
	if err != nil {
		t.Fatal(err)
	}
	if got == "" || (got[0] != 'd' && !('a' <= got[0] && got[0] <= 'z') && !('0' <= got[0] && got[0] <= '9')) {
		t.Fatalf("got %q", got)
	}
}

func TestShardFor(t *testing.T) {
	if got := ShardFor("onboarding-guide"); got != "on" {
		t.Fatalf("ShardFor = %q", got)
	}
	if got := ShardFor("a"); got != "a-" {
		t.Fatalf("ShardFor(a) = %q", got)
	}
}

func TestDocumentFolder(t *testing.T) {
	got := DocumentFolder("/lib", "onboarding-guide")
	if got != filepath.Join("/lib", "on", "onboarding-guide") {
		t.Fatalf("DocumentFolder = %q", got)
	}
}

func TestResolveExisting(t *testing.T) {
	dir := t.TempDir()
	// sharded
	sharded := DocumentFolder(dir, "hello-world")
	os.MkdirAll(sharded, 0o755)
	got, err := ResolveExisting(dir, "hello-world")
	if err != nil || got != sharded {
		t.Fatalf("ResolveExisting sharded = %q, %v", got, err)
	}
	// flat (legacy)
	flat := FlatDocumentFolder(dir, "legacy")
	os.MkdirAll(flat, 0o755)
	got, err = ResolveExisting(dir, "legacy")
	if err != nil || got != flat {
		t.Fatalf("ResolveExisting flat = %q, %v", got, err)
	}
	// not found
	_, err = ResolveExisting(dir, "nope")
	if err == nil {
		t.Fatal("expected error for missing document")
	}
}

func TestTimestampFromTempName(t *testing.T) {
	ts, ok := TimestampFromTempName("20261105-111111-temp.md")
	if !ok || ts != "20261105-111111" {
		t.Fatalf("got %q, %v", ts, ok)
	}
	_, ok = TimestampFromTempName("random.md")
	if ok {
		t.Fatal("expected ok=false")
	}
}

func TestNewVersionTimestamp(t *testing.T) {
	ts, err := NewVersionTimestamp()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 15 || ts[8] != '-' {
		t.Fatalf("unexpected format %q", ts)
	}
}

func TestShardForMultibyte(t *testing.T) {
	id, err := DocumentID("a日本語")
	if err != nil {
		t.Fatal(err)
	}
	shard := ShardFor(id)
	if shard != string([]rune(id)[:2]) {
		t.Fatalf("shard = %q", shard)
	}
	if !utf8.ValidString(shard) {
		t.Fatalf("shard not valid UTF-8: %q", shard)
	}
	// End-to-end: a CJK id creates, resolves, and lists.
	lib, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Create(id, "# CJK\n"); err != nil {
		t.Fatal(err)
	}
	ids, err := lib.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("list = %v, want [%s]", ids, id)
	}
}
