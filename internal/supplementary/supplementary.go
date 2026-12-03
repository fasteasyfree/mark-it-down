// Package supplementary handles binary/auxiliary file uploads attached to
// documents (spec: supplementary files). Files are stored in the document's
// supplementary/ folder and referenced from the markdown body as
// supplementary/<file>.
package supplementary

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxBytes caps a single upload (25 MiB).
const MaxBytes = 25 * 1024 * 1024

// storedNameRe matches the names we generate (never user-controlled).
var storedNameRe = regexp.MustCompile(`^sup-[0-9]+\.[A-Za-z0-9]{1,10}$`)

// safeExt extracts a lowercase extension (without the dot) from a filename,
// or "" if none. Restricts to alphanumerics with a 10-char cap.
func safeExt(originalName string) string {
	base := filepath.Base(originalName)
	dot := strings.LastIndex(base, ".")
	if dot < 0 {
		return ""
	}
	ext := strings.ToLower(base[dot+1:])
	if len(ext) > 10 {
		ext = ext[:10]
	}
	// allow alphanumerics and dashes only
	var b strings.Builder
	for _, r := range ext {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Upload stores one supplementary file inside dir and returns the stored name
// (not the path — callers append it to the folder).
func Upload(dir string, r io.Reader, originalName string) (storedName string, sizeBytes int64, err error) {
	body, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return "", 0, fmt.Errorf("read upload: %w", err)
	}
	if int64(len(body)) > MaxBytes {
		return "", 0, fmt.Errorf("file exceeds the 25 MiB limit")
	}
	if int64(len(body)) == 0 {
		return "", 0, fmt.Errorf("empty file")
	}
	base := filepath.Base(originalName)
	ext := safeExt(base)
	if ext == "" {
		ext = "bin"
	}
	storedName = fmt.Sprintf("sup-%d.%s", time.Now().UnixNano(), ext)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(filepath.Join(dir, storedName), body, 0o644); err != nil {
		return "", 0, fmt.Errorf("write file: %w", err)
	}
	return storedName, int64(len(body)), nil
}

// Refs extracts every supplementary file reference from a markdown body.
// Returns the set of stored file names referenced.
func Refs(body string) map[string]bool {
	refs := map[string]bool{}
	re := regexp.MustCompile(`supplementary/([A-Za-z0-9._-]+)`)
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		name := m[1]
		// A markdown link may have extra trailing characters — keep the file
		// name tight.
		if strings.ContainsAny(name, "/") {
			continue
		}
		// strip a trailing markdown-ish punctuation run
		name = strings.TrimRight(name, ".,;:!?)")
		if name == "" {
			continue
		}
		refs[name] = true
	}
	return refs
}

// List returns metadata for every supplementary file present in dir.
func List(dir string) ([]FileInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []FileInfo{}, nil
		}
		return nil, err
	}
	out := []FileInfo{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !storedNameRe.MatchString(name) {
			// also tolerate legacy/hand-written names without the sup- prefix
			if strings.ContainsAny(name, "\\/") {
				continue
			}
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, FileInfo{Name: name, SizeBytes: fi.Size()})
	}
	return out, nil
}

// FileInfo describes one stored supplementary file.
type FileInfo struct {
	Name     string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
}

// Cleanup deletes stored files not referenced by ANY of the supplied
// markdown bodies (current + every historical version). Returns the deleted
// names.
func Cleanup(dir string, bodies []string) ([]string, error) {
	referenced := map[string]bool{}
	for _, b := range bodies {
		for name := range Refs(b) {
			referenced[name] = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var deleted []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if referenced[name] {
			continue
		}
		if !storedNameRe.MatchString(name) {
			// leave non-generated files (e.g. hand-placed) alone
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			deleted = append(deleted, name)
		}
	}
	return deleted, nil
}

// ReadFile serves one stored supplementary file. Validates the name shape.
func ReadFile(dir, name string) ([]byte, error) {
	if !storedNameRe.MatchString(name) && !isPlainName(name) {
		return nil, fmt.Errorf("invalid file name")
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("not found")
		}
		return nil, err
	}
	return raw, nil
}

func isPlainName(name string) bool {
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return false
	}
	// only letters/digits/dot/dash/underscore
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
