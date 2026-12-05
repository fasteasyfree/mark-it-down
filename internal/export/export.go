// Package export renders a document to downloadable formats: markdown
// (plain file or a zip with the images folder) and self-contained HTML.
package export

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sym01/htmlsanitizer"
	"github.com/yuin/goldmark"
)

// Document is the source of truth for an export.
type Document struct {
	ID     string
	Title  string
	Body   string
	Folder string // absolute document folder (contains images/)
	// IncludeSupplementary includes the supplementary/ folder in the zip
	// (Markdown/HTML exports only).
	IncludeSupplementary bool
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "document"
	}
	return s
}

var imageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
}

func imageFiles(folder string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(folder, "images"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !imageExts[ext] {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

func supplementaryFiles(folder string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(folder, "supplementary"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

// remapImageRefs rewrites markdown image references (images/<id>.<ext>) so they
// point to the actual files on disk. Uploads store the file with a canonical
// extension while older markdown may reference another one (e.g. .jpeg vs
// .jpg), so a naive reference is broken for export while still resolving
// through the API image route (which matches by id). Mirrors the viewer.
func remapImageRefs(body, folder string) string {
	imagesDir := filepath.Join(folder, "images")
	entries, err := os.ReadDir(imagesDir)
	if err != nil {
		return body
	}
	byID := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if ext == "" || !imageExts[ext] {
			continue
		}
		id := strings.TrimSuffix(name, filepath.Ext(name))
		if _, ok := byID[id]; !ok {
			byID[id] = ext
		}
	}
	if len(byID) == 0 {
		return body
	}
	re := regexp.MustCompile(`!\[([^\]]*)\]\((images/[^)\s]+)\)`)
	return re.ReplaceAllStringFunc(body, func(m string) string {
		sub := re.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		ref := sub[2]
		file := filepath.Base(ref)
		ext := strings.ToLower(filepath.Ext(file))
		id := strings.TrimSuffix(file, filepath.Ext(file))
		if actual, ok := byID[id]; ok && actual != ext {
			return fmt.Sprintf("![%s](images/%s%s)", sub[1], id, actual)
		}
		return m
	})
}

func baseName(doc Document) string {
	raw := doc.Title
	if strings.TrimSpace(raw) == "" {
		raw = doc.ID
	}
	return slugify(raw)
}

// Markdown returns the markdown export. If the document has no images, it is
// returned as a plain .md file; otherwise a zip archive containing the
// markdown plus the images/ folder.
func Markdown(doc Document) ([]byte, string, string, error) {
	name := baseName(doc)
	images, err := imageFiles(doc.Folder)
	if err != nil {
		return nil, "", "", err
	}
	var supFiles []string
	if doc.IncludeSupplementary {
		supFiles, err = supplementaryFiles(doc.Folder)
		if err != nil {
			return nil, "", "", err
		}
	}
	body := remapImageRefs(doc.Body, doc.Folder)
	if len(images) == 0 && len(supFiles) == 0 {
		return []byte(body), name + ".md", "text/markdown; charset=utf-8", nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name + ".md")
	if err != nil {
		return nil, "", "", err
	}
	if _, err := w.Write([]byte(body)); err != nil {
		return nil, "", "", err
	}
	for _, img := range images {
		data, err := os.ReadFile(filepath.Join(doc.Folder, "images", img))
		if err != nil {
			return nil, "", "", fmt.Errorf("read image %s: %w", img, err)
		}
		w, err := zw.Create("images/" + img)
		if err != nil {
			return nil, "", "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", "", err
		}
	}
	for _, file := range supFiles {
		data, err := os.ReadFile(filepath.Join(doc.Folder, "supplementary", file))
		if err != nil {
			return nil, "", "", fmt.Errorf("read supplementary %s: %w", file, err)
		}
		w, err := zw.Create("supplementary/" + file)
		if err != nil {
			return nil, "", "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", "", err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", "", err
	}
	return buf.Bytes(), name + ".zip", "application/zip", nil
}

// HTML renders the markdown to a self-contained HTML page (images inlined as
// base64 data URIs) and returns a .html attachment. When the document has
// images, the HTML is wrapped in a zip archive together with the images/
// folder, exactly like the markdown export.
func HTML(doc Document) ([]byte, string, string, error) {
	name := baseName(doc)
	images, err := imageFiles(doc.Folder)
	if err != nil {
		return nil, "", "", err
	}
	var supFiles []string
	if doc.IncludeSupplementary {
		supFiles, err = supplementaryFiles(doc.Folder)
		if err != nil {
			return nil, "", "", err
		}
	}
	body := remapImageRefs(doc.Body, doc.Folder)
	var html bytes.Buffer
	if err := goldmark.Convert([]byte(body), &html); err != nil {
		return nil, "", "", fmt.Errorf("render markdown: %w", err)
	}
	// Sanitize the rendered body with the shared allowlist before wrapping it
	// in the HTML shell (data:-inlined images are added afterwards, so they
	// never pass through the sanitizer).
	sanitized, err := htmlsanitizer.SanitizeString(html.String())
	if err != nil {
		return nil, "", "", fmt.Errorf("sanitize rendered HTML: %w", err)
	}
	full := htmlShell(doc.Title, sanitized)
	if len(images) == 0 && len(supFiles) == 0 {
		return []byte(full), name + ".html", "text/html; charset=utf-8", nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name + ".html")
	if err != nil {
		return nil, "", "", err
	}
	if _, err := w.Write([]byte(full)); err != nil {
		return nil, "", "", err
	}
	for _, img := range images {
		data, err := os.ReadFile(filepath.Join(doc.Folder, "images", img))
		if err != nil {
			return nil, "", "", fmt.Errorf("read image %s: %w", img, err)
		}
		w, err := zw.Create("images/" + img)
		if err != nil {
			return nil, "", "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", "", err
		}
	}
	for _, file := range supFiles {
		data, err := os.ReadFile(filepath.Join(doc.Folder, "supplementary", file))
		if err != nil {
			return nil, "", "", fmt.Errorf("read supplementary %s: %w", file, err)
		}
		w, err := zw.Create("supplementary/" + file)
		if err != nil {
			return nil, "", "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", "", err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", "", err
	}
	return buf.Bytes(), name + ".zip", "application/zip", nil
}

// PDF renders the document to a PDF via the rayomd CLI executable. The
// executable path is resolved by the caller (typically config.Resolve).
// Images referenced relatively from the document folder (images/...) work
// because the temporary Markdown file is written inside the document folder.
// pdfTimeout bounds a single rayomd invocation. A package var (not config)
// so tests can shorten it without a new editable key.
var pdfTimeout = 60 * time.Second

func PDF(doc Document, rayomdPath string) ([]byte, string, string, error) {
	name := baseName(doc)
	if strings.TrimSpace(rayomdPath) == "" {
		return nil, "", "", fmt.Errorf("rayomd executable path is not configured")
	}
	if fi, err := os.Stat(rayomdPath); err != nil || fi.IsDir() {
		return nil, "", "", fmt.Errorf("rayomd executable not found at %s", rayomdPath)
	}
	// Stage the Markdown inside the document folder so relative image paths
	// resolve, then invoke rayomd and read its PDF output.
	tmpMd, err := os.CreateTemp(doc.Folder, ".pdf-export-*.md")
	if err != nil {
		return nil, "", "", err
	}
	tmpMdPath := tmpMd.Name()
	defer os.Remove(tmpMdPath)
	if _, err := tmpMd.WriteString(remapImageRefs(doc.Body, doc.Folder)); err != nil {
		tmpMd.Close()
		return nil, "", "", err
	}
	tmpMd.Close()
	outDir, err := os.MkdirTemp("", "mdkd-pdf-*")
	if err != nil {
		return nil, "", "", err
	}
	defer os.RemoveAll(outDir)
	outPdf := filepath.Join(outDir, name+".pdf")
	ctx, cancel := context.WithTimeout(context.Background(), pdfTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, rayomdPath, "--export", tmpMdPath, outPdf)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, "", "", fmt.Errorf("rayomd timed out after %s", pdfTimeout)
		}
		return nil, "", "", fmt.Errorf("rayomd failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	data, err := os.ReadFile(outPdf)
	if err != nil {
		return nil, "", "", fmt.Errorf("read PDF output: %w", err)
	}
	return data, name + ".pdf", "application/pdf", nil
}

// PDFAvailable reports whether the given rayomd path is an executable file.
func PDFAvailable(rayomdPath string) bool {
	if strings.TrimSpace(rayomdPath) == "" {
		return false
	}
	fi, err := os.Stat(rayomdPath)
	if err != nil || fi.IsDir() {
		return false
	}
	return fi.Mode()&0o111 != 0
}

func htmlShell(title, body string) string {
	t := htmlEscape(title)
	return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>` + t + `</title>
<style>
body{font-family:Georgia,'Times New Roman',serif;max-width:46rem;margin:3rem auto;padding:0 1.25rem;color:#222;line-height:1.65}
h1,h2,h3,h4{line-height:1.25;margin-top:1.6em}
h1{font-size:1.9rem;border-bottom:1px solid #ddd;padding-bottom:.3em}
code,pre{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
code{background:#f4f4f4;padding:.1em .35em;border-radius:4px;font-size:.9em}
pre{background:#f6f8fa;padding:1em;border-radius:8px;overflow:auto;border:1px solid #e3e3e3}
pre code{background:none;padding:0}
blockquote{border-left:4px solid #ddd;margin-left:0;padding-left:1em;color:#555}
img{max-width:100%;height:auto;border-radius:6px;margin:.5em 0}
table{border-collapse:collapse;width:100%}
th,td{border:1px solid #ccc;padding:.4em .6em;text-align:left}
hr{border:none;border-top:1px solid #ddd;margin:2em 0}
.download-footer{color:#888;font-size:.75rem;margin-top:3rem;text-align:center;border-top:1px solid #eee;padding-top:.75rem}
</style>
</head>
<body>
` + body + `
<footer class="download-footer">Exported from Mark It Down · ` + t + `</footer>
</body>
</html>
`
}

func htmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	)
	return r.Replace(s)
}

// DownloadHeader writes download headers for an attachment response.
func DownloadHeader(w http.ResponseWriter, filename, contentType string) {
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
}
