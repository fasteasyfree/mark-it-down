// Package metadata loads/saves and validates meta.json (spec §2.3).
package metadata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Meta is the on-disk metadata sidecar (spec §2.3).
// Status is intentionally not persisted: with no status concept, a committed
// document is already published. The legacy field is tolerated on load.
type Meta struct {
	Title         string     `json:"title"`
	Slug          string     `json:"slug"`
	Tags          []string   `json:"tags"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	CreatedBy     string     `json:"createdBy"`
	UpdatedBy     string     `json:"updatedBy"`
	Status        string     `json:"-"`
	LockedBy      string     `json:"lockedBy,omitempty"`
	LockedAt      *time.Time `json:"lockedAt,omitempty"`
	LockExpiresAt *time.Time `json:"lockExpiresAt,omitempty"`
	// DeletedAt marks the document as trashed (set when moved to __DELETED__,
	// cleared on restore). The retention-based purge job keys off this.
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
	// Description is a brief synopsis of the document (plain text). It is
	// stored WITHOUT the template prefix — the prefix is added at display time
	// (TemplatePrefix).
	Description string `json:"description,omitempty"`
	// TemplatePrefix is the prefix frozen in when the document was created
	// from a template that had one. Never user-editable.
	TemplatePrefix string `json:"templatePrefix,omitempty"`
	// TemplateID is the name of the template the document was created from
	// (e.g. "notes.md"); empty for documents not created from a template.
	// Used to look up the template's colour for homepage avatars/accents.
	TemplateID string `json:"templateId,omitempty"`
}

// UnmarshalJSON tolerates empty strings ("" or null) for the lock timestamps
// — an on-disk meta.json with blanked lock fields must still load.
func (m *Meta) UnmarshalJSON(data []byte) error {
	type Alias Meta
	type tmpMeta struct {
		Alias
		LockedAt      *string `json:"lockedAt"`
		LockExpiresAt *string `json:"lockExpiresAt"`
	}
	var t tmpMeta
	if err := json.Unmarshal(data, &t); err != nil {
		return err
	}
	*m = Meta(t.Alias)
	lockAt, err := parseLockTime(t.LockedAt)
	if err != nil {
		return err
	}
	expiresAt, err := parseLockTime(t.LockExpiresAt)
	if err != nil {
		return err
	}
	// Tolerate a half-blanked lock (holder set but timestamps missing/blank):
	// treat the document as unlocked rather than failing the load.
	if m.LockedBy != "" && (lockAt == nil || expiresAt == nil) {
		m.LockedBy = ""
	}
	m.LockedAt = lockAt
	m.LockExpiresAt = expiresAt
	if m.LockedBy == "" {
		m.LockedAt = nil
		m.LockExpiresAt = nil
	}
	return nil
}

func parseLockTime(s *string) (*time.Time, error) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z07:00"} {
		if t, err := time.Parse(layout, strings.TrimSpace(*s)); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("parsing lock time %q: unrecognized format", *s)
}

// ErrInvalid is returned when meta.json fails validation.
type ErrInvalid struct{ Reason string }

func (e *ErrInvalid) Error() string { return "invalid meta.json: " + e.Reason }

// New creates a fresh valid meta for a new document, stamping createdAt/updatedAt.
func New(slug, title, createdBy string) *Meta {
	now := time.Now().UTC()
	return &Meta{
		Title:     title,
		Slug:      slug,
		Tags:      []string{},
		CreatedAt: now,
		UpdatedAt: now,
		CreatedBy: createdBy,
		UpdatedBy: createdBy,
	}
}

// Validate checks the meta against spec rules. Callers must ensure
// preApprovedTags is populated when policy == "pre-approved".
func (m *Meta) Validate(preApprovedTags []string, tagsPolicy string) error {
	if m.Slug == "" {
		return &ErrInvalid{Reason: "slug required"}
	}
	if m.Title == "" {
		return &ErrInvalid{Reason: "title required"}
	}
	// Tags: normalize, dedupe, validate policy.
	seen := map[string]bool{}
	out := []string{}
	for _, t := range m.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		if tagsPolicy == "pre-approved" && !contains(preApprovedTags, t) {
			return &ErrInvalid{Reason: fmt.Sprintf("tag %q not in pre-approved list", t)}
		}
		out = append(out, t)
	}
	m.Tags = out
	sort.Strings(m.Tags)
	if m.LockedBy != "" {
		if m.LockedAt == nil {
			return &ErrInvalid{Reason: "lockedBy set but lockedAt missing"}
		}
		if m.LockExpiresAt == nil {
			return &ErrInvalid{Reason: "lockedBy set but lockExpiresAt missing"}
		}
		if !m.LockExpiresAt.After(*m.LockedAt) {
			return &ErrInvalid{Reason: "lockExpiresAt must be after lockedAt"}
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Save writes meta.json atomically-ish (temp + rename).
func (m *Meta) Save(folder string) error {
	if err := m.ValidateNoTags(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal meta: %w", err)
	}
	// Unique temp name: concurrent saves (handler + job) must not clobber
	// each other's intermediate file before the atomic rename.
	f, err := os.CreateTemp(folder, ".meta.json.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp meta: %w", err)
	}
	tmp := f.Name()
	final := filepath.Join(folder, "meta.json")
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("write meta: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("close temp meta: %w", err)
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("chmod temp meta: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rename meta: %w", err)
	}
	return nil
}

// ValidateNoTags skips tag policy validation (caller already validated);
// required checks remain.
func (m *Meta) ValidateNoTags() error {
	if m.Slug == "" {
		return &ErrInvalid{Reason: "slug required"}
	}
	if m.Title == "" {
		return &ErrInvalid{Reason: "title required"}
	}
	return nil
}

// Load reads and validates meta.json at the given folder.
func Load(folder string, preApprovedTags []string, tagsPolicy string) (*Meta, error) {
	data, err := os.ReadFile(filepath.Join(folder, "meta.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("meta.json not found in %s", folder)
		}
		return nil, fmt.Errorf("read meta.json: %w", err)
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, &ErrInvalid{Reason: "invalid JSON: " + err.Error()}
	}
	if err := m.Validate(preApprovedTags, tagsPolicy); err != nil {
		return nil, err
	}
	return &m, nil
}

// LoadTolerant reads meta.json WITHOUT policy/consistency validation — used
// by read paths so a document still renders when its tags predate a policy
// change or its lock fields are half-written. An error is returned only when
// the file is missing, unreadable, or unparseable.
func LoadTolerant(folder string) (*Meta, error) {
	data, err := os.ReadFile(filepath.Join(folder, "meta.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("meta.json not found in %s", folder)
		}
		return nil, fmt.Errorf("read meta.json: %w", err)
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, &ErrInvalid{Reason: "invalid JSON: " + err.Error()}
	}
	return &m, nil
}

// ApplyUpdated stamps updatedAt/updatedBy.
func (m *Meta) ApplyUpdated(updatedBy string) {
	m.UpdatedAt = time.Now().UTC()
	m.UpdatedBy = updatedBy
}
