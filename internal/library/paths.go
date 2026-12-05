// Package library implements filesystem access for the document store:
// document CRUD, current/history/temp/image paths, shard-aware layout.
package library

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// DocumentID normalizes a raw ID into a lowercase slug that is safe for both
// the filesystem and the shard scheme (spec §5.0). It must start with an
// ASCII letter or digit.
func DocumentID(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "", fmt.Errorf("document ID required")
	}
	// Normalize non-ASCII: map well-known Latin letters to ASCII equivalents
	// and strip everything else. Deterministic by construction.
	r := strings.NewReplacer(
		"ä", "a", "à", "a", "á", "a", "â", "a", "ã", "a", "å", "a",
		"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
		"ì", "i", "í", "i", "î", "i", "ï", "i",
		"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o",
		"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y",
		"ñ", "n", "ß", "ss",
	)
	raw = r.Replace(raw)
	// Strip non [a-z0-9-] and collapse runs of separators into a single dash.
	var b strings.Builder
	lastDash := false
	for _, ch := range raw {
		switch {
		case unicode.IsLetter(ch) || unicode.IsDigit(ch):
			b.WriteRune(unicode.ToLower(ch))
			lastDash = false
		case ch == '-' || ch == '_' || unicode.IsSpace(ch):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			// ignore other punctuation
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" {
		return "", fmt.Errorf("document ID normalizes to empty value")
	}
	// Must start with an ASCII letter or digit.
	first := rune(id[0])
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		id = "d-" + id
	}
	return id, nil
}

// ShardFor returns the shard subfolder name for a document ID (spec §5.0):
// the first two characters of the (already normalized) ID, lowercased.
func ShardFor(id string) string {
	// Slice by runes so multi-byte IDs (e.g. CJK) always produce valid
	// UTF-8 shard names.
	r := []rune(id)
	if len(r) < 2 {
		return id + "-" // short ID: keep it identifiable
	}
	return string(r[:2])
}

// DocumentFolder returns the on-disk folder for a document (spec §5.0).
// The shard prefix is filesystem-organization only; nothing else sees it.
func DocumentFolder(libraryRoot, id string) string {
	return filepath.Join(libraryRoot, ShardFor(id), id)
}

// FlatDocumentFolder is the legacy flat location used for backward-compat
// detection (spec §5.0).
func FlatDocumentFolder(libraryRoot, id string) string {
	return filepath.Join(libraryRoot, id)
}

// ResolveExisting locates an existing document by trying the sharded layout
// first and falling back to the legacy flat location (spec §5.0).
// Returns the absolute path or an error if not found.
func ResolveExisting(libraryRoot, id string) (string, error) {
	sharded := DocumentFolder(libraryRoot, id)
	if fi, err := os.Stat(sharded); err == nil && fi.IsDir() {
		return sharded, nil
	}
	flat := FlatDocumentFolder(libraryRoot, id)
	if fi, err := os.Stat(flat); err == nil && fi.IsDir() {
		return flat, nil
	}
	return "", fmt.Errorf("document %q not found", id)
}

var tempFileRe = regexp.MustCompile(`^([0-9]{8}-[0-9]{6})-temp\.md$`)

// TimestampFromTempName extracts the editing-start timestamp from a temp file
// name (spec §5.2). Returns ok=false if the name does not match.
func TimestampFromTempName(name string) (string, bool) {
	m := tempFileRe.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// timeNow is a package-level clock; tests may substitute it.
var timeNow = time.Now

// NewVersionTimestamp returns the standard timestamp format used in file names
// and records (yyyymmdd-hhmmss).
func NewVersionTimestamp() (string, error) {
	return timeNow().Format("20060102-150405"), nil
}
