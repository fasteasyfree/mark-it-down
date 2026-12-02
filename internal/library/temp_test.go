package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteTempCreatesOnce(t *testing.T) {
	root := t.TempDir()
	lib, _ := New(root)
	id, _ := lib.Create("doc", "x")
	name1, err := WriteTemp(root, id, "v1", "user")
	if err != nil {
		t.Fatal(err)
	}
	name2, err := WriteTemp(root, id, "v2", "user")
	if err != nil {
		t.Fatal(err)
	}
	if name1 != name2 {
		t.Fatalf("expected same temp file, got %q vs %q", name1, name2)
	}
	if !strings.HasSuffix(name1, "-temp.md") {
		t.Fatalf("bad name %q", name1)
	}
	// content reflects last write
	content, err := ReadTemp(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if content != "v2" {
		t.Fatalf("content = %q", content)
	}
	// sidecar exists
	folder, _ := ResolveExisting(root, id)
	sidecars, _ := os.ReadDir(filepath.Join(folder, "temp"))
	foundJSON := false
	for _, e := range sidecars {
		if strings.HasSuffix(e.Name(), ".json") {
			foundJSON = true
		}
	}
	if !foundJSON {
		t.Fatal("sidecar json missing")
	}
}

func TestHasTemp(t *testing.T) {
	root := t.TempDir()
	lib, _ := New(root)
	id, _ := lib.Create("doc", "x")
	ok, _, err := HasTemp(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected no temp before edit")
	}
	WriteTemp(root, id, "v", "u")
	ok, _, err = HasTemp(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected temp after edit")
	}
}

func TestPurgeTemp(t *testing.T) {
	root := t.TempDir()
	lib, _ := New(root)
	id, _ := lib.Create("doc", "x")
	WriteTemp(root, id, "v", "u")
	if err := PurgeTemp(root, id); err != nil {
		t.Fatal(err)
	}
	ok, _, _ := HasTemp(root, id)
	if ok {
		t.Fatal("temp should be gone")
	}
}

func TestReadTempMissing(t *testing.T) {
	root := t.TempDir()
	lib, _ := New(root)
	id, _ := lib.Create("doc", "x")
	content, err := ReadTemp(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if content != "" {
		t.Fatalf("content = %q", content)
	}
}

func TestTempMetaLegacyLastUpdatedAt(t *testing.T) {
	const legacy = `{"user":"editor.alice","lastUpdatedAt":"2026-12-01T10:00:00Z"}`
	var meta TempMeta
	if err := json.Unmarshal([]byte(legacy), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.User != "editor.alice" {
		t.Fatalf("user = %q", meta.User)
	}
	if meta.UpdatedAt.IsZero() || meta.UpdatedAt.Format("2006-01-02T15:04:05Z07:00") != "2026-12-01T10:00:00Z" {
		t.Fatalf("updatedAt = %v", meta.UpdatedAt)
	}
	const current = `{"user":"editor.alice","updatedAt":"2026-12-02T10:00:00Z"}`
	meta = TempMeta{}
	if err := json.Unmarshal([]byte(current), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.UpdatedAt.IsZero() || meta.UpdatedAt.Format("2006-01-02T15:04:05Z07:00") != "2026-12-02T10:00:00Z" {
		t.Fatalf("updatedAt = %v", meta.UpdatedAt)
	}
}
