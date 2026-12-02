// Package export renders a document to downloadable formats: markdown
// (plain file or a zip with the images folder) and self-contained HTML.
package export

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sym01/htmlsanitizer"
	"github.com/yuin/goldmark"
)

// Document is the source of truth for an export.
type Document struct {
	ID     string
	Title  string
	Body   string
	Folder string // absolute document folder (contains images/)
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
	if len(images) == 0 {
		return []byte(doc.Body), name + ".md", "text/markdown; charset=utf-8", nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name + ".md")
	if err != nil {
		return nil, "", "", err
	}
	if _, err := w.Write([]byte(doc.Body)); err != nil {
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
	if err := zw.Close(); err != nil {
		return nil, "", "", err
	}
	return buf.Bytes(), name + ".zip", "application/zip", nil
}

// HTML renders the markdown to a self-contained HTML page (images inlined as
// base64 data URIs) and returns a .html attachment.
func HTML(doc Document) ([]byte, string, string, error) {
	name := baseName(doc)
	images, err := imageFiles(doc.Folder)
	if err != nil {
		return nil, "", "", err
	}
	var html bytes.Buffer
	if err := goldmark.Convert([]byte(doc.Body), &html); err != nil {
		return nil, "", "", fmt.Errorf("render markdown: %w", err)
	}
	// Sanitize the rendered body with the shared allowlist before wrapping it
	// in the HTML shell (data:-inlined images are added afterwards, so they
	// never pass through the sanitizer).
	sanitized, err := htmlsanitizer.SanitizeString(html.String())
	if err != nil {
		return nil, "", "", fmt.Errorf("sanitize rendered HTML: %w", err)
	}
	body := inlineImages(sanitized, doc, images)
	full := htmlShell(doc.Title, body)
	return []byte(full), name + ".html", "text/html; charset=utf-8", nil
}

// inlineImages replaces relative image sources with data URIs.
func inlineImages(html string, doc Document, images []string) string {
	imageMap := map[string]bool{}
	for _, img := range images {
		imageMap[img] = true
	}
	re := regexp.MustCompile(`<img([^>]*?)src="(images/[^"]+)"([^>]*)>`)
	return re.ReplaceAllStringFunc(html, func(m string) string {
		parts := re.FindStringSubmatch(m)
		filename := strings.TrimPrefix(parts[2], "images/")
		if !imageMap[filename] {
			return m
		}
		data, err := os.ReadFile(filepath.Join(doc.Folder, "images", filename))
		if err != nil {
			return m
		}
		ct := mime.TypeByExtension(filepath.Ext(filename))
		if ct == "" {
			ct = "image/png"
		}
		b64 := base64.StdEncoding.EncodeToString(data)
		return fmt.Sprintf(`<img%ssrc="data:%s;base64,%s"%s>`, parts[1], ct, b64, parts[3])
	})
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
