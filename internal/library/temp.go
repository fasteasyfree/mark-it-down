package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TempMeta is the sidecar for a scratch document (spec §5.2).
// The JSON key is `updatedAt` (matching meta.json); legacy `lastUpdatedAt`
// files are still read so older scratch files keep working.
type TempMeta struct {
	User      string    `json:"user"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// UnmarshalJSON tolerates the legacy `lastUpdatedAt` key on disk.
func (m *TempMeta) UnmarshalJSON(data []byte) error {
	type raw struct {
		User                string    `json:"user"`
		UpdatedAt           time.Time `json:"updatedAt"`
		LegacyLastUpdatedAt time.Time `json:"lastUpdatedAt"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	m.User = r.User
	m.UpdatedAt = r.UpdatedAt
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = r.LegacyLastUpdatedAt
	}
	return nil
}

// WriteTemp creates or updates the scratch file for the document (spec §5.2).
// The temp file is created with the editing-start timestamp on first edit and
// updated in place on subsequent edits. Returns the temp file name.
func WriteTemp(root, id, content, user string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return "", err
	}
	tmpDir := filepath.Join(folder, "temp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", err
	}
	// Find existing temp file (keep the editing-start timestamp).
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return "", err
	}
	var tempMD, tempJSON string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "-temp.md") {
			tempMD = filepath.Join(tmpDir, name)
			tempJSON = strings.TrimSuffix(tempMD, ".md") + ".json"
			break
		}
	}
	if tempMD == "" {
		ts, err := NewVersionTimestamp()
		if err != nil {
			return "", err
		}
		tempMD = filepath.Join(tmpDir, ts+"-temp.md")
		tempJSON = strings.TrimSuffix(tempMD, ".md") + ".json"
	}
	if err := os.WriteFile(tempMD, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write temp: %w", err)
	}
	meta := TempMeta{
		User:      user,
		UpdatedAt: time.Now().UTC(),
	}
	data, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(tempJSON, data, 0o644); err != nil {
		return "", fmt.Errorf("write temp sidecar: %w", err)
	}
	return filepath.Base(tempMD), nil
}

// ReadTemp returns the scratch content for the document, or empty string if
// no temp file exists.
func ReadTemp(root, id string) (string, error) {
	id, err := DocumentID(id)
	if err != nil {
		return "", err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return "", err
	}
	tmpDir := filepath.Join(folder, "temp")
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "-temp.md") {
			data, err := os.ReadFile(filepath.Join(tmpDir, name))
			if err != nil {
				return "", err
			}
			return string(data), nil
		}
	}
	return "", nil
}

// HasTemp reports whether a scratch file exists for the document.
func HasTemp(root, id string) (bool, time.Time, error) {
	id, err := DocumentID(id)
	if err != nil {
		return false, time.Time{}, err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return false, time.Time{}, err
	}
	tmpDir := filepath.Join(folder, "temp")
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, time.Time{}, nil
		}
		return false, time.Time{}, err
	}
	var latest time.Time
	found := false
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-temp.md") {
			found = true
			fi, err := e.Info()
			if err == nil && fi.ModTime().After(latest) {
				latest = fi.ModTime()
			}
		}
	}
	return found, latest, nil
}

// PurgeTemp removes every scratch file (and sidecar) for the document.
func PurgeTemp(root, id string) error {
	id, err := DocumentID(id)
	if err != nil {
		return err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return err
	}
	tmpDir := filepath.Join(folder, "temp")
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		os.Remove(filepath.Join(tmpDir, e.Name()))
	}
	return nil
}

// TempInfo returns the parsed sidecar for the existing temp file, plus whether
// one exists. If no temp file exists, found is false and info is nil.
func TempInfo(root, id string) (info *TempMeta, found bool, err error) {
	id, err = DocumentID(id)
	if err != nil {
		return nil, false, err
	}
	folder, err := ResolveExisting(root, id)
	if err != nil {
		return nil, false, err
	}
	tmpDir := filepath.Join(folder, "temp")
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, "-temp.md") {
			continue
		}
		sidecarPath := filepath.Join(tmpDir, strings.TrimSuffix(name, ".md")+".json")
		data, err := os.ReadFile(sidecarPath)
		if err != nil {
			return nil, true, nil // temp exists but sidecar is unreadable
		}
		var meta TempMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			return nil, true, nil
		}
		return &meta, true, nil
	}
	return nil, false, nil
}
