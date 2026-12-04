// Package templates implements the markdown-template system used when
// creating new documents. Templates are markdown files stored in a
// configurable directory (default: "templates" under the application root).
package templates

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Template describes one available template. Name is the file name
// (e.g. "notes.md"); Label is the display name (file name without extension).
type Template struct {
	Name  string `json:"name"`
	Label string `json:"label"`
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
		out = append(out, Template{Name: e.Name(), Label: strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))})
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
