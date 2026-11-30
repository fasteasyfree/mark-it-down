// Package cache implements the SQLite read-through cache (spec §11).
// It is rebuildable from the filesystem at any time and is never authoritative.
package cache

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Entry is a cached document record.
type Entry struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Tags        []string        `json:"tags"`
	Status      string          `json:"status"`
	CreatedAt   string          `json:"createdAt"`
	UpdatedAt   string          `json:"updatedAt"`
	UpdatedBy   string          `json:"updatedBy"`
	LockedBy    string          `json:"lockedBy"`
	VersionCount int           `json:"versionCount"`
	Body        string          `json:"body,omitempty"` // optional: for search
}

// Cache is a SQLite-backed read-through cache.
type Cache struct {
	db *sql.DB
}

// Open opens (and creates if necessary) the cache database.
func Open(dbPath string) (*Cache, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open cache: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Cache{db: db}, nil
}

// Close closes the underlying database.
func (c *Cache) Close() error { return c.db.Close() }

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS documents (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL DEFAULT 'draft',
  created_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  updated_by TEXT NOT NULL DEFAULT '',
  locked_by TEXT NOT NULL DEFAULT '',
  version_count INTEGER NOT NULL DEFAULT 0,
  body TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS tag_index (
  tag TEXT NOT NULL,
  doc_id TEXT NOT NULL,
  PRIMARY KEY (tag, doc_id)
);
`)
	return err
}

// Put writes or replaces a document entry.
func (c *Cache) Put(e Entry) error {
	tags, _ := json.Marshal(e.Tags)
	_, err := c.db.Exec(`
INSERT INTO documents (id, title, tags, status, created_at, updated_at, updated_by, locked_by, version_count, body)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  title=excluded.title, tags=excluded.tags, status=excluded.status,
  created_at=excluded.created_at, updated_at=excluded.updated_at, updated_by=excluded.updated_by,
  locked_by=excluded.locked_by, version_count=excluded.version_count, body=excluded.body
`, e.ID, e.Title, string(tags), e.Status, e.CreatedAt, e.UpdatedAt, e.UpdatedBy, e.LockedBy, e.VersionCount, e.Body)
	if err != nil {
		return err
	}
	// Rebuild tag index for this doc
	if _, err := c.db.Exec(`DELETE FROM tag_index WHERE doc_id = ?`, e.ID); err != nil {
		return err
	}
	for _, t := range e.Tags {
		if t == "" {
			continue
		}
		if _, err := c.db.Exec(`INSERT OR IGNORE INTO tag_index (tag, doc_id) VALUES (?, ?)`, t, e.ID); err != nil {
			return err
		}
	}
	return nil
}

// Get returns the cached entry, or nil if not present.
func (c *Cache) Get(id string) (*Entry, error) {
	var e Entry
	var tags string
	err := c.db.QueryRow(`
SELECT id, title, tags, status, created_at, updated_at, updated_by, locked_by, version_count, body
FROM documents WHERE id = ?`, id).Scan(&e.ID, &e.Title, &tags, &e.Status, &e.CreatedAt, &e.UpdatedAt, &e.UpdatedBy, &e.LockedBy, &e.VersionCount, &e.Body)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(tags), &e.Tags)
	return &e, nil
}

// Delete removes a document's cache entries.
func (c *Cache) Delete(id string) error {
	if _, err := c.db.Exec(`DELETE FROM documents WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := c.db.Exec(`DELETE FROM tag_index WHERE doc_id = ?`, id)
	return err
}

// List returns all cached document IDs.
func (c *Cache) List() ([]string, error) {
	rows, err := c.db.Query(`SELECT id FROM documents ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ByTag returns all document IDs carrying the tag.
func (c *Cache) ByTag(tag string) ([]string, error) {
	rows, err := c.db.Query(`SELECT doc_id FROM tag_index WHERE tag = ? ORDER BY doc_id`, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PurgeAll deletes every cache row. Used for full rebuilds (spec §10).
func (c *Cache) PurgeAll() error {
	if _, err := c.db.Exec(`DELETE FROM documents`); err != nil {
		return err
	}
	_, err := c.db.Exec(`DELETE FROM tag_index`)
	return err
}

// Count returns the number of cached documents.
func (c *Cache) Count() (int, error) {
	var n int
	err := c.db.QueryRow(`SELECT COUNT(*) FROM documents`).Scan(&n)
	return n, err
}
