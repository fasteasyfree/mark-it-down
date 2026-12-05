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
// DisplayName is the friendly name stored in the sidecar metadata (empty when
// unset — Label is the fallback). Snippet is a short plain-text excerpt of the
// template body; ModTime is the file modification time in "2006-01-02 15:04:05"
// form (empty when unavailable). Prefix is the (optional) display prefix frozen
// into documents created from this template — empty when the template has no
// sidecar metadata. Color is the (optional) pastel hex colour (#rrggbb) used
// for the template avatar / list accent — empty when unset.
type Template struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	DisplayName string `json:"displayName"`
	Snippet     string `json:"snippet"`
	ModTime     string `json:"modTime"`
	Prefix      string `json:"prefix"`
	Color       string `json:"color"`
}

// Sidecar holds the optional per-template metadata stored next to the
// template file as "<name>.md.meta.json". Name is the friendly template name
// (shown in dropdowns); Prefix is the frozen display prefix; Color is the
// pastel accent colour.
type Sidecar struct {
	Name   string `json:"name,omitempty"`
	Prefix string `json:"prefix,omitempty"`
	Color  string `json:"color,omitempty"`
}

// colorRe validates #rrggbb hex colours.
var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidColor reports whether s is a valid #rrggbb hex colour.
func ValidColor(s string) bool {
	return colorRe.MatchString(strings.TrimSpace(s))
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
	if r := []rune(text); len(r) > max {
		text = strings.TrimSpace(string(r[:max])) + "…"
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
		sc := Meta(dir, e.Name())
		t.Prefix = sc.Prefix
		t.Color = sc.Color
		t.DisplayName = sc.Name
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

// Meta reads the template's sidecar metadata file (<name>.md.meta.json, e.g.
// "notes.md.meta.json"). A missing, unreadable or corrupt file simply yields
// the zero Sidecar — the metadata is an optional courtesy, never required.
// The values are stored verbatim (no markdown processing).
func Meta(dir, name string) Sidecar {
	var sc Sidecar
	if !validName(name) {
		return sc
	}
	path := filepath.Join(dir, name+".meta.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return sc
	}
	var raw struct {
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
		Color  string `json:"color"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return sc
	}
	sc.Name = strings.TrimSpace(raw.Name)
	sc.Prefix = strings.TrimSpace(raw.Prefix)
	if c := strings.TrimSpace(raw.Color); ValidColor(c) {
		sc.Color = strings.ToLower(c)
	}
	return sc
}

// Prefix reads the template's prefix from its sidecar metadata file.
// Deprecated in favour of Meta; kept for callers that only need the prefix.
func Prefix(dir, name string) string {
	return Meta(dir, name).Prefix
}

// WriteMeta writes the template's sidecar metadata file. All values are
// optional; when all are empty the sidecar is removed (if present) so no
// stale metadata lingers.
func WriteMeta(dir, fileName, displayName, prefix, color string) error {
	if !validName(fileName) {
		return fmt.Errorf("invalid template name %q", fileName)
	}
	displayName = strings.TrimSpace(displayName)
	prefix = strings.TrimSpace(prefix)
	color = strings.TrimSpace(color)
	if color != "" && !ValidColor(color) {
		return fmt.Errorf("invalid colour %q (expected #rrggbb)", color)
	}
	path := filepath.Join(dir, fileName+".meta.json")
	if displayName == "" && prefix == "" && color == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove template metadata %q: %w", fileName, err)
		}
		return nil
	}
	data, err := json.MarshalIndent(Sidecar{Name: displayName, Prefix: prefix, Color: strings.ToLower(color)}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode template metadata: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write template metadata %q: %w", fileName, err)
	}
	return nil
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
	return CreateWithMeta(dir, name, content, "", "", "")
}

// CreateWithMeta is Create plus the optional sidecar metadata (friendly
// name, display prefix + pastel colour) written next to the new template
// file. The colour must be a #rrggbb hex string when non-empty. If the file
// write or the metadata write fails, the partially created template is
// removed again.
func CreateWithMeta(dir, name, content, displayName, prefix, color string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("template content must not be empty")
	}
	color = strings.TrimSpace(color)
	if color != "" && !ValidColor(color) {
		return "", fmt.Errorf("invalid colour %q (expected #rrggbb)", color)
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
	// Tolerate a name given without the extension (the management page
	// derives the slug and shows "slug.md"; the extension is implied).
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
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
	if err := WriteMeta(dir, name, displayName, prefix, color); err != nil {
		os.Remove(path)
		return "", err
	}
	return name, nil
}

// Delete removes the named template file together with its sidecar metadata
// file (when present). Documents created from the template are unaffected —
// their content was copied at creation time and their frozen metadata keeps
// working; only the live colour/prefix lookups stop resolving.
func Delete(dir, name string) error {
	path, err := Resolve(dir, name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("template %q not found", name)
		}
		return fmt.Errorf("delete template %q: %w", name, err)
	}
	metaPath := filepath.Join(dir, name+".meta.json")
	if err := os.Remove(metaPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete template metadata %q: %w", name, err)
	}
	return nil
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
