package images

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	// Minimal valid PNG header (magic bytes + IHDR)
	png := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89,
	}
	return png
}

func TestUploadRequiresDescription(t *testing.T) {
	dir := t.TempDir()
	_, _, err := Upload(dir, bytes.NewReader(pngBytes(t)), "x.png", "", "u")
	if err == nil {
		t.Fatal("expected error for missing description")
	}
}

func TestUploadWritesFileAndSidecar(t *testing.T) {
	dir := t.TempDir()
	id, sidecar, err := Upload(dir, bytes.NewReader(pngBytes(t)), "photo.png", "A photo", "u")
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("empty image ID")
	}
	files, _ := os.ReadDir(dir)
	if len(files) < 2 {
		t.Fatalf("expected image + sidecar, got %d files", len(files))
	}
	if sidecar == nil || sidecar.Description != "A photo" {
		t.Fatalf("bad sidecar: %+v", sidecar)
	}
	if sidecar.SizeBytes == 0 {
		t.Fatal("bad sidecar size")
	}
	loaded, err := ReadSidecar(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || loaded.OriginalName != "photo.png" {
		t.Fatalf("loaded sidecar: %+v", loaded)
	}
}

func TestUploadRejectsBadMime(t *testing.T) {
	dir := t.TempDir()
	// plain text masquerading as png via extension
	_, _, err := Upload(dir, strings.NewReader("hello world"), "x.png", "desc", "u")
	if err == nil {
		t.Fatal("expected error for non-image content")
	}
}

// Oversize uploads must be rejected explicitly, never silently truncated.
func TestUploadRejectsOversize(t *testing.T) {
	dir := t.TempDir()
	big := make([]byte, MaxUploadBytes+1024)
	copy(big, pngBytes(t)) // keep a valid header for readability
	_, _, err := Upload(dir, bytes.NewReader(big), "big.png", "too large", "u")
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversize error, got %v", err)
	}
}

func TestImageRefs(t *testing.T) {
	body := "hello ![alt](images/img-1.png) and ![other](images/img-2.png)\no mention"
	refs := ImageRefs(body)
	if !refs["img-1"] || !refs["img-2"] {
		t.Fatalf("refs = %v", refs)
	}
}

func TestImageRefsRawPath(t *testing.T) {
	refs := ImageRefs("see images/img-9.png for details")
	if !refs["img-9"] {
		t.Fatalf("refs = %v", refs)
	}
}

func TestCleanup(t *testing.T) {
	dir := t.TempDir()
	png := pngBytes(t)
	os.WriteFile(filepath.Join(dir, "img-a.png"), png, 0o644)
	os.WriteFile(filepath.Join(dir, "img-b.png"), png, 0o644)
	os.WriteFile(filepath.Join(dir, "img-a.json"), []byte(`{}`), 0o644)
	os.WriteFile(filepath.Join(dir, "img-b.json"), []byte(`{}`), 0o644)
	deleted, err := Cleanup(dir, []string{"referenced: images/img-a.png"})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "img-b" {
		t.Fatalf("deleted = %v", deleted)
	}
	if _, err := os.Stat(filepath.Join(dir, "img-a.png")); err != nil {
		t.Fatal("img-a.png should remain")
	}
	if _, err := os.Stat(filepath.Join(dir, "img-b.png")); !os.IsNotExist(err) {
		t.Fatal("img-b.png should be deleted")
	}
}

func TestCleanupMissingDir(t *testing.T) {
	deleted, err := Cleanup(filepath.Join(t.TempDir(), "nope"), []string{"anything"})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted = %v", deleted)
	}
}

func TestReadSidecarMissing(t *testing.T) {
	s, err := ReadSidecar(t.TempDir(), "nope")
	if err != nil || s != nil {
		t.Fatalf("got %v, %v", s, err)
	}
}

func TestCleanupAcrossHistoricalBodies(t *testing.T) {
	dir := t.TempDir()
	png := pngBytes(t)
	os.WriteFile(filepath.Join(dir, "img-hist.png"), png, 0o644)
	os.WriteFile(filepath.Join(dir, "img-hist.json"), []byte(`{}`), 0o644)
	os.WriteFile(filepath.Join(dir, "img-unused.png"), png, 0o644)
	// current body does NOT reference img-hist; the historical body does.
	deleted, err := Cleanup(dir, []string{
		"# current body (no images)",
		"# historical body\n\n![pic](images/img-hist.png)",
	})
	if err != nil {
		t.Fatal(err)
	}
	// only the unreferenced image is deleted
	if len(deleted) != 1 || deleted[0] != "img-unused" {
		t.Fatalf("deleted = %v", deleted)
	}
	if _, err := os.Stat(filepath.Join(dir, "img-hist.png")); err != nil {
		t.Fatal("img-hist.png must survive a historical reference")
	}
}
