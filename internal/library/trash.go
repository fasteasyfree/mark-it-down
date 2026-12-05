// Deleted-document trash support: a document is moved — never permanently
// removed — into a `__DELETED__` directory under the library root. The trash
// keeps the same shard layout as the live library (AA/DOC-ID). Only the
// permanent-delete job and the admin "Permanently delete" action ever remove
// a document from the trash.
package library

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// TrashDirName is the name of the trash directory under the library root.
const TrashDirName = "__DELETED__"

// TrashDir returns the absolute path of the trash directory under root.
func TrashDir(root string) string {
	return filepath.Join(root, TrashDirName)
}

// ResolveTrashExisting locates a document currently in the trash, matching
// the shard layout used for live documents. Returns an error if not found.
func ResolveTrashExisting(root, id string) (string, error) {
	trash := filepath.Join(TrashDir(root), ShardFor(id), id)
	if fi, err := os.Stat(trash); err == nil && fi.IsDir() {
		return trash, nil
	}
	return "", fmt.Errorf("document %q not found in trash", id)
}

// MoveToTrash moves a live document into the trash. It refuses to move a
// document that does not exist or that is already in the trash. The moved
// document keeps its relative layout inside the trash directory.
func MoveToTrash(root, id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return "", err
	}
	// Refuse to "delete" a document that is already in the trash.
	if _, err := ResolveTrashExisting(root, id); err == nil {
		return "", fmt.Errorf("document %q is already in the trash", id)
	}
	target := filepath.Join(TrashDir(root), ShardFor(id), id)
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("document %q already exists in the trash", id)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", fmt.Errorf("mkdir trash: %w", err)
	}
	if err := os.Rename(folder, target); err != nil {
		return "", fmt.Errorf("move to trash: %w", err)
	}
	// If we removed the last document from a shard, remove the shard dir.
	shard := filepath.Join(root, ShardFor(id))
	if entries, err := os.ReadDir(shard); err == nil && len(entries) == 0 {
		os.Remove(shard)
	}
	return id, nil
}

// RestoreFromTrash moves a trashed document back into the live library.
func RestoreFromTrash(root, id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	trashFolder, err := ResolveTrashExisting(root, id)
	if err != nil {
		return "", err
	}
	target := DocumentFolder(root, id)
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("document %q already exists in the library", id)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", fmt.Errorf("mkdir library: %w", err)
	}
	if err := os.Rename(trashFolder, target); err != nil {
		return "", fmt.Errorf("restore from trash: %w", err)
	}
	// Remove the trash shard dir if it is now empty.
	trashShard := filepath.Join(TrashDir(root), ShardFor(id))
	if entries, err := os.ReadDir(trashShard); err == nil && len(entries) == 0 {
		os.Remove(trashShard)
	}
	return id, nil
}

// ListDeleted returns the IDs of all documents currently in the trash,
// sorted by ID.
func ListDeleted(root string) ([]string, error) {
	trash := TrashDir(root)
	entries, err := os.ReadDir(trash)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("list trash: %w", err)
	}
	ids := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if looksLikeShard(e.Name()) {
			sub, err := os.ReadDir(filepath.Join(trash, e.Name()))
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
		// legacy flat trash entry
		if hasCurrentMD(filepath.Join(trash, e.Name())) {
			ids[e.Name()] = true
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// PurgeDeleted permanently removes a document from the trash. Returns the
// document ID.
func PurgeDeleted(root, id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveTrashExisting(root, id)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(folder); err != nil {
		return "", fmt.Errorf("purge deleted document: %w", err)
	}
	// Remove an empty trash shard dir.
	shard := filepath.Join(TrashDir(root), ShardFor(id))
	if entries, err := os.ReadDir(shard); err == nil && len(entries) == 0 {
		os.Remove(shard)
	}
	return id, nil
}

// The (*Library) methods below hold the library mutex around the
// package-level trash functions so trash operations serialise with
// Create/Update/Delete on the same Library instance. Handlers should
// prefer these over the free functions.

// MoveToTrash moves a live document to the trash (method form, mutex-held).
func (l *Library) MoveToTrash(id string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return MoveToTrash(l.Root, id)
}

// RestoreFromTrash moves a trashed document back to the live library
// (method form, mutex-held).
func (l *Library) RestoreFromTrash(id string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return RestoreFromTrash(l.Root, id)
}

// PurgeDeleted permanently removes a trashed document (method form,
// mutex-held).
func (l *Library) PurgeDeleted(id string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return PurgeDeleted(l.Root, id)
}
