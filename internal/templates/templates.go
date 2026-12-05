// Package templates implements the markdown-template system used when
// creating new documents. Templates are markdown files stored in a
// configurable directory (default: "templates" under the application root).
package templates

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Template describes one available template. Name is the file name
// (e.g. "notes.md"); Label is the display name (file name without extension).
// Snippet is a short plain-text excerpt of the template body; ModTime is the
// file modification time in "2006-01-02 15:04:05" form (empty when unavailable).
// Prefix is the (optional) display prefix frozen into documents created from
// this template — empty when the template has no sidecar metadata.
type Template struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Snippet string `json:"snippet"`
	ModTime string `json:"modTime"`
	Prefix  string `json:"prefix"`
}

var (
	// markdown emphasis/heading/link/code/reference noise to strip for the snippet
	snippetNoise = regexp.MustCompile(`[#*_` + "`" + `>\-]`)
	snippetLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	snippetSpace = regexp.MustCompile(`\s+`)
)

// snippetFor extracts a short plain-text excerpt from the template body.
// Headings are kept as plain text (without the '#'s), other markdown is
// stripped, and the result is truncated to ~160 characters.
func snippetFor(content string) string {
	// take the first few non-empty lines
	var lines []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lines = append(lines, line)
		if len(lines) >= 3 {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	joined := strings.Join(lines, " ")
	// keep the link text, drop the URL
	joined = snippetLink.ReplaceAllString(joined, "$1")
	text := snippetNoise.ReplaceAllString(joined, " ")
	text = snippetSpace.ReplaceAllString(text, " ")
	text = strings.TrimSpace(text)
	const max = 160
	if len(text) > max {
		text = strings.TrimSpace(text[:max]) + "…"
	}
	return text
}

// List returns the available templates in dir, sorted by name. A missing
// directory is not an error — it simply yields no templates.
func List(dir string) ([]Template, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read templates dir: %w", err)
	}
	var out []Template
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		t := Template{Name: e.Name(), Label: strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))}
		path := filepath.Join(dir, e.Name())
		if data, err := os.ReadFile(path); err == nil {
			t.Snippet = snippetFor(string(data))
		}
		t.Prefix = Prefix(dir, e.Name())
		if st, err := e.Info(); err == nil {
			t.ModTime = st.ModTime().Format("2006-01-02 15:04:05")
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// validName rejects names that could escape the template directory.
func validName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		return false
	}
	return true
}

// Resolve returns the absolute path for the given template name, refusing
// anything that is not a simple .md file name.
func Resolve(dir, name string) (string, error) {
	if !validName(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	path := filepath.Join(dir, name)
	// Belt-and-braces: the resolved path must stay inside dir.
	cleanDir := filepath.Clean(dir)
	cleanPath := filepath.Clean(path)
	if cleanPath != filepath.Join(cleanDir, name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	if _, err := os.Stat(cleanPath); err != nil {
		return "", fmt.Errorf("template %q not found", name)
	}
	return cleanPath, nil
}

// Prefix reads the template's prefix from its sidecar metadata file
// (<name>.meta.json, e.g. "notes.md.meta.json"). A missing or unreadable file
// simply yields an empty prefix — the prefix is an optional courtesy, never
// required. The prefix is stored verbatim (no markdown processing).
func Prefix(dir, name string) string {
	if !validName(name) {
		return ""
	}
	path := filepath.Join(dir, name+".meta.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var meta struct {
		Prefix string `json:"prefix"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return ""
	}
	return strings.TrimSpace(meta.Prefix)
}

// Load reads and returns the content of the named template.
func Load(dir, name string) (string, error) {
	path, err := Resolve(dir, name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read template %q: %w", name, err)
	}
	return string(data), nil
}

// Create writes a new template file with the given content. If name is empty,
// the next available "untitled-N.md" file name is chosen. An existing file is
// never overwritten.
func Create(dir, name, content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("template content must not be empty")
	}
	if name == "" {
		for i := 1; ; i++ {
			candidate := fmt.Sprintf("untitled-%d.md", i)
			if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
				name = candidate
				break
			}
		}
	}
	if !validName(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("template %q already exists", name)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("template %q: %w", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write template %q: %w", name, err)
	}
	return name, nil
}

// Save overwrites the named template file with the given content. The file
// must already exist (templates are created outside the application; the
// management page manages them in place) and the content must be non-empty.
func Save(dir, name, content string) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("template %q: content must not be empty", name)
	}
	path, err := Resolve(dir, name)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write template %q: %w", name, err)
	}
	return nil
}
