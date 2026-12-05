package library

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Library manages a document library on the filesystem (spec §5).
// All paths are shard-aware; the shard prefix never leaves this package.
type Library struct {
	Root string
	mu   sync.Mutex // serializes mutating operations (spec §8)
}

// New opens a library at the given root. The root must already exist.
func New(root string) (*Library, error) {
	fi, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("library root: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("library root %s is not a directory", root)
	}
	return &Library{Root: root}, nil
}

// Create creates a new document with the given (raw) ID and markdown content.
// The ID is normalized (spec §5.0). Existing documents are not overwritten.
func (l *Library) Create(rawID, content string) (string, error) {
	id, err := DocumentID(rawID)
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	folder := DocumentFolder(l.Root, id)
	if _, err := os.Stat(folder); err == nil {
		return "", fmt.Errorf("document %q already exists", id)
	}
	if err := os.MkdirAll(filepath.Join(folder, "history"), 0o755); err != nil {
		return "", fmt.Errorf("mkdir history: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "temp"), 0o755); err != nil {
		return "", fmt.Errorf("mkdir temp: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(folder, "images"), 0o755); err != nil {
		return "", fmt.Errorf("mkdir images: %w", err)
	}
	if err := os.WriteFile(filepath.Join(folder, "current.md"), []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write current.md: %w", err)
	}
	// Minimal meta.json created by caller (spec §2.3); library leaves it absent.
	return id, nil
}

// Read returns the current content of a document.
func (l *Library) Read(id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(folder, "current.md"))
	if err != nil {
		return "", fmt.Errorf("read current.md: %w", err)
	}
	return string(data), nil
}

// Update replaces current.md content.
func (l *Library) Update(id, content string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(folder, "current.md"), []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write current.md: %w", err)
	}
	return id, nil
}

// Delete removes the document tree. Refuses to delete if the document does
// not exist.
func (l *Library) Delete(id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(folder); err != nil {
		return "", fmt.Errorf("delete: %w", err)
	}
	// If we deleted a shard-level EMPTY directory, remove it (spec §5.0).
	shard := filepath.Join(l.Root, ShardFor(id))
	if entries, err := os.ReadDir(shard); err == nil && len(entries) == 0 {
		os.Remove(shard)
	}
	return id, nil
}

// List returns all documents currently present in the library (shard-aware
// and legacy-flat), sorted by ID.
func (l *Library) List() ([]string, error) {
	ids := map[string]bool{}
	entries, err := os.ReadDir(l.Root)
	if err != nil {
		return nil, fmt.Errorf("list library: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if looksLikeShard(name) {
			// shard subfolder: contents are documents
			sub, err := os.ReadDir(filepath.Join(l.Root, name))
			if err != nil {
				continue
			}
			for _, s := range sub {
				if s.IsDir() {
					ids[s.Name()] = true
				}
			}
			continue
		}
		// maybe a legacy flat document
		if hasCurrentMD(filepath.Join(l.Root, name)) {
			ids[name] = true
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// IsShardDirName reports whether name is a shard directory name: exactly
// two runes (not bytes — multibyte shards from CJK IDs qualify), excluding
// traversal/hidden characters. Shared with the scanner job so shard
// detection cannot drift between listing and pruning.
func IsShardDirName(name string) bool {
	r := []rune(name)
	if len(r) != 2 {
		return false
	}
	for _, c := range r {
		if c == '.' || c == '/' || c == '\\' {
			return false
		}
	}
	return true
}

func looksLikeShard(name string) bool { return IsShardDirName(name) }

func hasCurrentMD(folder string) bool {
	_, err := os.Stat(filepath.Join(folder, "current.md"))
	return err == nil
}

// TempDir returns the temp/ directory of the given document.
func (l *Library) TempDir(id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, "temp"), nil
}

// HistoryDir returns the history/ directory of the given document.
func (l *Library) HistoryDir(id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, "history"), nil
}

// ImagesDir returns the images/ directory of the given document.
func (l *Library) ImagesDir(id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(l.Root, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, "images"), nil
}

// DeleteDocumentFolder is a test/dev helper. Not for production use.
func DeleteDocumentFolder(folder string) error {
	return os.RemoveAll(folder)
}
