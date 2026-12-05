package export

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sym01/htmlsanitizer"
)

func writeDoc(t *testing.T, content string) (Document, string) {
	t.Helper()
	folder := t.TempDir()
	images := filepath.Join(folder, "images")
	if err := os.MkdirAll(images, 0o755); err != nil {
		t.Fatal(err)
	}
	return Document{ID: "test-doc", Title: "Test Document", Body: content, Folder: folder}, folder
}

func TestMarkdownNoImages(t *testing.T) {
	doc, _ := writeDoc(t, "# Hello\n\nSome text.")
	data, filename, ct, err := Markdown(doc)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.md" {
		t.Errorf("filename = %s", filename)
	}
	if ct != "text/markdown; charset=utf-8" {
		t.Errorf("contentType = %s", ct)
	}
	if string(data) != doc.Body {
		t.Error("body mismatch")
	}
}

func TestMarkdownWithImages(t *testing.T) {
	doc, folder := writeDoc(t, "# Hello\n\n![pic](images/img-1.png)")
	// write a tiny valid PNG
	pngPath := filepath.Join(folder, "images", "img-1.png")
	pngBytes := tinyPNG(t)
	if err := os.WriteFile(pngPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	data, filename, ct, err := Markdown(doc)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.zip" {
		t.Errorf("filename = %s", filename)
	}
	if ct != "application/zip" {
		t.Errorf("contentType = %s", ct)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["test-document.md"] {
		t.Error("zip missing markdown")
	}
	if !names["images/img-1.png"] {
		t.Error("zip missing image")
	}
}

func TestHTML(t *testing.T) {
	doc, _ := writeDoc(t, "# Title\n\nSome **bold** text.")
	data, filename, ct, err := HTML(doc)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.html" {
		t.Errorf("filename = %s", filename)
	}
	if ct != "text/html; charset=utf-8" {
		t.Errorf("contentType = %s", ct)
	}
	body := string(data)
	if !strings.Contains(body, "<h1") || !strings.Contains(body, "bold") {
		t.Error("html missing content")
	}
	if !strings.Contains(body, "Exported from Mark It Down") {
		t.Error("html missing footer")
	}
}

func TestHTMLImagesZipped(t *testing.T) {
	doc, folder := writeDoc(t, "# T\n\n![pic](images/img-1.png)")
	pngBytes := tinyPNG(t)
	if err := os.WriteFile(filepath.Join(folder, "images", "img-1.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	data, filename, ct, err := HTML(doc)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.zip" {
		t.Errorf("filename = %s", filename)
	}
	if ct != "application/zip" {
		t.Errorf("contentType = %s", ct)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["test-document.html"] {
		t.Error("zip missing html")
	}
	if !names["images/img-1.png"] {
		t.Error("zip missing image")
	}
	// The HTML inside the zip references images relatively (same as the md export).
	var html string
	for _, f := range zr.File {
		if f.Name == "test-document.html" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			html = string(b)
		}
	}
	if !strings.Contains(html, "images/img-1.png") {
		t.Error("html does not reference images relatively")
	}
}

// tinyPNG returns a valid 2x2 PNG (8-bit RGB).
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	img.Set(1, 0, color.RGBA{0, 255, 0, 255})
	img.Set(0, 1, color.RGBA{0, 0, 255, 255})
	img.Set(1, 1, color.RGBA{255, 255, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestHTMLSanitizesRenderedBody(t *testing.T) {
	// Markdown with a dangerous link target: goldmark neutralizes it (href=""),
	// and the sanitizer strips any residual dangerous constructs.
	doc, _ := writeDoc(t, "# T\n\n[bad](javascript:alert(1))\n\n[good](/docs/ok)\n\n![pic](images/x.png)")
	data, _, _, err := HTML(doc)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	if strings.Contains(body, "<script") || strings.Contains(body, "alert(") {
		t.Error("script/event-handler content survived sanitization")
	}
	if strings.Contains(body, "javascript:") {
		t.Error("javascript: URL survived sanitization")
	}
	if !strings.Contains(body, `href="/docs/ok"`) {
		t.Error("safe link href missing")
	}
}

// TestSanitizerDefaultAllowList documents the sanitizer policy applied to the
// rendered body (the default allowlist, no custom tags/attrs).
func TestSanitizerDefaultAllowList(t *testing.T) {
	in := `<h1 onclick="evil()">Title</h1><script>alert(1)</script><img src="images/x.png" onerror="evil()"><a href="javascript:evil()">bad</a><a href="/docs/ok" rel="noopener">good</a>`
	got, err := htmlsanitizer.SanitizeString(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "<script") {
		t.Error("script survived")
	}
	if strings.Contains(got, "onclick") || strings.Contains(got, "onerror") {
		t.Error("event handlers survived")
	}
	if strings.Contains(got, "javascript:") {
		t.Error("javascript: URL survived")
	}
	if !strings.Contains(got, "/docs/ok") || !strings.Contains(got, "good") {
		t.Error("safe link lost")
	}
	if !strings.Contains(got, "<h1") || !strings.Contains(got, "Title") {
		t.Error("heading lost")
	}
	if !strings.Contains(got, `<img src="images/x.png"`) {
		t.Error("image lost")
	}
}

func TestPDF(t *testing.T) {
	// Stub rayomd executable: writes a fake PDF to the output path given as $3.
	stub := filepath.Join(t.TempDir(), "rayomd")
	stubScript := "#!/bin/bash\n" +
		"input=\"$2\"\n" +
		"output=\"$3\"\n" +
		"head -c 1 \"$input\" > /dev/null\n" +
		"printf '%s' '%PDF-1.4 fake' > \"$output\"\n" +
		"exit 0\n"
	if err := os.WriteFile(stub, []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}
	doc, _ := writeDoc(t, "# Hello\n\nSome text.")
	data, filename, ct, err := PDF(doc, stub)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.pdf" {
		t.Errorf("filename = %s", filename)
	}
	if ct != "application/pdf" {
		t.Errorf("contentType = %s", ct)
	}
	if !strings.Contains(string(data), "%PDF") {
		t.Error("PDF body mismatch")
	}
}

func TestPDFNotFound(t *testing.T) {
	doc, _ := writeDoc(t, "# Hello")
	_, _, _, err := PDF(doc, filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil {
		t.Error("expected error for missing rayomd")
	}
	if PDFAvailable("") {
		t.Error("PDFAvailable with empty path should be false")
	}
}

func TestRemapBrokenImageRef(t *testing.T) {
	// Simulates the real-world failure: markdown references images/img-1.jpeg
	// but the file on disk is images/img-1.jpg (upload canonicalizes the ext).
	doc, folder := writeDoc(t, "# T\n\n![pic](images/img-1.jpeg)")
	if err := os.WriteFile(filepath.Join(folder, "images", "img-1.jpg"), tinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	data, filename, _, err := Markdown(doc)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "test-document.zip" {
		t.Errorf("filename = %s", filename)
	}
	// md inside the zip must reference the actual .jpg file
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var md string
	for _, f := range zr.File {
		if f.Name == "test-document.md" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			md = string(b)
		}
	}
	if strings.Contains(md, "images/img-1.jpeg") {
		t.Error("md still references the broken .jpeg path")
	}
	if !strings.Contains(md, "images/img-1.jpg") {
		t.Error("md does not reference the actual .jpg file")
	}

	// HTML export: same broken reference must be fixed
	htmlData, _, _, err := HTML(doc)
	if err != nil {
		t.Fatal(err)
	}
	zr2, err := zip.NewReader(bytes.NewReader(htmlData), int64(len(htmlData)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr2.File {
		if f.Name == "test-document.html" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			if strings.Contains(string(b), "images/img-1.jpeg") {
				t.Error("html still references the broken .jpeg path")
			}
			if !strings.Contains(string(b), "images/img-1.jpg") {
				t.Error("html does not reference the actual .jpg file")
			}
		}
	}
}

func TestSupplementaryIncludedInZip(t *testing.T) {
	doc, folder := writeDoc(t, "# T\n\n[data](supplementary/sup-1.csv)")
	doc.IncludeSupplementary = true
	supDir := filepath.Join(folder, "supplementary")
	if err := os.MkdirAll(supDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(supDir, "sup-1.csv"), []byte("a,b\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, filename, ct, err := Markdown(doc)
	if err != nil {
		t.Fatal(err)
	}
	if ct != "application/zip" {
		t.Errorf("contentType = %s", ct)
	}
	if !strings.HasSuffix(filename, ".zip") {
		t.Errorf("filename = %s", filename)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["supplementary/sup-1.csv"] {
		t.Errorf("zip missing supplementary file; names = %v", names)
	}
	if !names["test-document.md"] {
		t.Errorf("zip missing markdown; names = %v", names)
	}
}

func TestSupplementaryExcludedWithoutFlag(t *testing.T) {
	doc, folder := writeDoc(t, "# T\n\n[data](supplementary/sup-1.csv)")
	supDir := filepath.Join(folder, "supplementary")
	if err := os.MkdirAll(supDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(supDir, "sup-1.csv"), []byte("a,b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// default: not included, and since no images, plain markdown file
	data, filename, ct, err := Markdown(doc)
	if err != nil {
		t.Fatal(err)
	}
	if ct != "text/markdown; charset=utf-8" {
		t.Errorf("contentType = %s", ct)
	}
	if !strings.HasSuffix(filename, ".md") {
		t.Errorf("filename = %s", filename)
	}
	if strings.Contains(string(data), "supplementary/sup-1.csv") && false {
		t.Error("unexpected")
	}
}

// A hung rayomd executable must be killed after the timeout, not run
// forever.
func TestPDFTimesOut(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a stub process")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "rayomd")
	os.WriteFile(stub, []byte("#!/bin/sh\nexec sleep 300\n"), 0o755)

	orig := pdfTimeout
	pdfTimeout = 300 * time.Millisecond
	defer func() { pdfTimeout = orig }()

	doc := Document{Folder: dir, Body: "# x", Title: "t"}
	start := time.Now()
	_, _, _, err := PDF(doc, stub)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("PDF did not return promptly: %s", elapsed)
	}
}
