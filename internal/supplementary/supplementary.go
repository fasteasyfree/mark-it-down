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
)

// DefaultMaxBytes caps a single upload (25 MiB). Callers may pass a smaller
// or larger limit (e.g. from the config file); MaxUploadBytes is a sane
// absolute ceiling (100 MiB).
const (
	DefaultMaxBytes = 25 * 1024 * 1024
	MaxUploadBytes  = 100 * 1024 * 1024
)

// safeExtRe matches a short safe extension.
var safeExtRe = regexp.MustCompile(`^[a-z0-9-]{1,10}$`)

// safeNameRe matches names we store: letters/digits/dot/dash/underscore,
// no leading dot (so they are never dotfiles), no path separators.
var safeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// safeExt extracts a lowercase extension (without the dot) from a filename,
// or "" if none is safe.
func safeExt(originalName string) string {
	base := filepath.Base(originalName)
	dot := strings.LastIndex(base, ".")
	if dot <= 0 {
		return ""
	}
	ext := strings.ToLower(base[dot+1:])
	if !safeExtRe.MatchString(ext) {
		return ""
	}
	return ext
}

// sanitizeStem maps an arbitrary stem to a safe one: characters outside
// [A-Za-z0-9._-] become underscores, collapsed to avoid overly long names.
func sanitizeStem(stem string) string {
	var b strings.Builder
	lastWasUnderscore := false
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
			lastWasUnderscore = false
		} else {
			// collapse runs of unsafe characters into a single underscore
			if !lastWasUnderscore {
				b.WriteByte('_')
				lastWasUnderscore = true
			}
		}
	}
	stem = strings.Trim(b.String(), "._-")
	if stem == "" {
		return "file"
	}
	if len(stem) > 100 {
		stem = stem[:100]
		stem = strings.TrimSuffix(strings.TrimRight(stem, "._-"), ".")
	}
	return stem
}

// sanitizeBase maps an arbitrary original filename to a safe stored name
// that keeps the original extension (and stem, as far as possible).
// Unsafe characters (e.g. spaces, slashes, punctuation) are replaced with
// underscores; the file is never renamed to a path-like name.
func sanitizeBase(originalName string) (stem, ext string) {
	base := filepath.Base(originalName)
	dot := strings.LastIndex(base, ".")
	if dot > 0 {
		candidateExt := strings.ToLower(base[dot+1:])
		if safeExtRe.MatchString(candidateExt) {
			ext = candidateExt
			stem = sanitizeStem(base[:dot])
			return stem, ext
		}
	}
	return sanitizeStem(base), ""
}

// dedupeName returns a non-conflicting name inside dir based on the
// candidate ("name.ext" -> "name-1.ext", "name-2.ext", ...). Returns the
// candidate unchanged when it does not exist.
func dedupeName(dir, candidate string) string {
	if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
		return candidate
	}
	ext := ""
	dot := strings.LastIndex(candidate, ".")
	stem := candidate
	if dot > 0 {
		ext = candidate[dot:]
		stem = candidate[:dot]
	}
	for i := 1; i < 10_000; i++ {
		next := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if _, err := os.Stat(filepath.Join(dir, next)); os.IsNotExist(err) {
			return next
		}
	}
	return candidate
}

// Upload stores one supplementary file inside dir, keeping (a sanitized form
// of) the original filename, and returns the stored name. The caller must
// pass a maxBytes limit (typically from the config file; use DefaultMaxBytes
// when unconfigured). Files larger than maxBytes are rejected.
func Upload(dir string, r io.Reader, originalName string, maxBytes int) (storedName string, sizeBytes int64, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxBytes > MaxUploadBytes {
		maxBytes = MaxUploadBytes
	}
	body, err := io.ReadAll(io.LimitReader(r, int64(maxBytes)+1))
	if err != nil {
		return "", 0, fmt.Errorf("read upload: %w", err)
	}
	if int64(len(body)) > int64(maxBytes) {
		return "", 0, fmt.Errorf("file exceeds the %s limit", humanBytes(maxBytes))
	}
	if int64(len(body)) == 0 {
		return "", 0, fmt.Errorf("empty file")
	}
	stem, ext := sanitizeBase(originalName)
	if ext == "" {
		ext = "bin"
	}
	candidate := stem + "." + ext
	if !safeNameRe.MatchString(candidate) {
		// extremely defensive: fall back to a safe synthetic name
		candidate = "file.bin"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	storedName = dedupeName(dir, candidate)
	if err := os.WriteFile(filepath.Join(dir, storedName), body, 0o644); err != nil {
		return "", 0, fmt.Errorf("write file: %w", err)
	}
	return storedName, int64(len(body)), nil
}

func humanBytes(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := unit, 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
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

// FileInfo describes one stored supplementary file.
type FileInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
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
		// Only serve files whose names are safe to reference/link.
		if !safeNameRe.MatchString(name) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, FileInfo{Name: name, SizeBytes: fi.Size()})
	}
	return out, nil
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
		// Only delete files whose names are safe to reference/link; leave
		// anything else (e.g. hand-placed files) alone.
		if !safeNameRe.MatchString(name) {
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
	if !safeNameRe.MatchString(name) {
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
