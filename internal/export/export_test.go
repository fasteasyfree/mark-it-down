package export

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestHTMLImagesInlined(t *testing.T) {
	doc, folder := writeDoc(t, "# T\n\n![pic](images/img-1.png)")
	pngBytes := tinyPNG(t)
	if err := os.WriteFile(filepath.Join(folder, "images", "img-1.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	data, _, _, err := HTML(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "data:image/png;base64,") {
		t.Error("images not inlined as data URIs")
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
