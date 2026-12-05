// Package versioning implements timestamp-based snapshots, retention,
// restore, and pruned.log (spec §2.4, §5.1, §5.2).
package versioning

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// timeNow is a package-level clock; tests may substitute it.
var timeNow = time.Now

func nowTimestamp() string {
	return timeNow().Format("20060102-150405")
}

// VersionRecord is stored alongside a snapshot in history/<ts>.json.
type VersionRecord struct {
	Timestamp string `json:"timestamp"`
	Author    string `json:"author"`
	Comment   string `json:"comment"`
}

var snapRe = regexp.MustCompile(`^([0-9]{8}-[0-9]{6}(?:-[0-9]+)?)\.md$`)

// tsRe validates a bare snapshot timestamp (callers derive it from URLs, so
// traversal like "../.." must never reach the filesystem).
var tsRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}(?:-[0-9]+)?$`)

// Commit writes a new version snapshot (history/<ts>.md) and record
// (history/<ts>.json). The comment is required (spec §5.1).
func Commit(historyDir, id, content, author, comment string) (string, error) {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return "", fmt.Errorf("change comment required")
	}
	if _, err := os.Stat(historyDir); err != nil {
		return "", fmt.Errorf("history dir: %w", err)
	}
	ts := nowTimestamp()
	// Disambiguate same-second commits deterministically.
	ts = disambiguateTimestamp(historyDir, ts)
	snapPath := filepath.Join(historyDir, ts+".md")
	jsonPath := filepath.Join(historyDir, ts+".json")
	if err := os.WriteFile(snapPath, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write snapshot: %w", err)
	}
	rec := VersionRecord{Timestamp: ts, Author: author, Comment: comment}
	data, _ := json.MarshalIndent(rec, "", "  ")
	if err := os.WriteFile(jsonPath, data, 0o644); err != nil {
		return "", fmt.Errorf("write record: %w", err)
	}
	return ts, nil
}

// disambiguateTimestamp returns a unique timestamp by appending -N suffixes.
func disambiguateTimestamp(historyDir, ts string) string {
	candidate := ts
	n := 1
	for {
		if _, err := os.Stat(filepath.Join(historyDir, candidate+".md")); os.IsNotExist(err) {
			return candidate
		}
		n++
		candidate = fmt.Sprintf("%s-%d", ts, n)
	}
}

// sortKey converts a snapshot timestamp to a lexicographically-sortable
// key. Disambiguation suffixes (-2, -10, …) must compare numerically, not
// as strings ("-10" must sort after "-2").
func sortKey(ts string) string {
	base, n := ts, 0
	// A plain timestamp has exactly one '-' (between date and time); a
	// disambiguated one has two, the last segment being the suffix.
	if i := strings.LastIndexByte(ts, '-'); i > 0 && strings.Contains(ts[:i], "-") {
		if v, err := strconv.Atoi(ts[i+1:]); err == nil {
			base, n = ts[:i], v
		}
	}
	return fmt.Sprintf("%s-%08d", base, n)
}

// Snapshots returns all snapshot timestamps in historyDir, sorted ascending
// (base timestamp, then disambiguation suffix numerically).
func Snapshots(historyDir string) ([]string, error) {
	entries, err := os.ReadDir(historyDir)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if m := snapRe.FindStringSubmatch(e.Name()); m != nil {
			out = append(out, m[1])
		}
	}
	sort.Slice(out, func(i, j int) bool { return sortKey(out[i]) < sortKey(out[j]) })
	return out, nil
}

// ReadSnapshot returns the content of a snapshot (history/<ts>.md).
func ReadSnapshot(historyDir, ts string) (string, error) {
	if !tsRe.MatchString(ts) {
		return "", fmt.Errorf("invalid snapshot timestamp %q", ts)
	}
	path := filepath.Join(historyDir, ts+".md")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read snapshot %s: %w", ts, err)
	}
	return string(data), nil
}

// ReadRecord returns the JSON record for a timestamp, or nil if absent.
func ReadRecord(historyDir, ts string) (*VersionRecord, error) {
	if !tsRe.MatchString(ts) {
		return nil, fmt.Errorf("invalid snapshot timestamp %q", ts)
	}
	data, err := os.ReadFile(filepath.Join(historyDir, ts+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var rec VersionRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// Restore writes the content of snapshot ts to currentPath, then commits a
// new version so the restored state enters history as a new snapshot (spec
// §2.4: history is never overwritten). Returns the new timestamp.
func Restore(historyDir, currentPath, ts, author, comment string) (string, error) {
	content, err := ReadSnapshot(historyDir, ts)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(currentPath, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write restored current.md: %w", err)
	}
	newTs, err := Commit(historyDir, "", content, author, comment)
	if err != nil {
		return "", err
	}
	return newTs, nil
}

// Prune removes the oldest snapshots beyond maxVersionsPerDocument and appends
// one line per removed artifact to pruned.log (spec §5.1, §5.2).
func Prune(historyDir string, maxVersions int) ([]string, error) {
	if maxVersions < 1 {
		return nil, fmt.Errorf("maxVersions must be >= 1")
	}
	snaps, err := Snapshots(historyDir)
	if err != nil {
		return nil, err
	}
	if len(snaps) <= maxVersions {
		return nil, nil
	}
	type entry struct {
		ts      string
		comment string
	}
	var toRemove []entry
	// keep the newest maxVersions, prune oldest
	for _, ts := range snaps[:len(snaps)-maxVersions] {
		rec, _ := ReadRecord(historyDir, ts)
		comment := ""
		if rec != nil {
			comment = rec.Comment
		}
		toRemove = append(toRemove, entry{ts, comment})
	}
	logPath := filepath.Join(historyDir, "pruned.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open pruned.log: %w", err)
	}
	defer f.Close()
	now := nowTimestamp()
	var removed []string
	for _, e := range toRemove {
		// Remove the two artifacts (snapshot and record).
		for _, suffix := range []string{".md", ".json"} {
			os.Remove(filepath.Join(historyDir, e.ts+suffix))
		}
		fmt.Fprintf(f, "%s  history/%s.md  \"%s\"\n", now, e.ts, e.comment)
		removed = append(removed, e.ts)
	}
	return removed, nil
}

// PurgeTempFile removes the temp files for the given document. Called on a
// successful commit (spec §5.2). Best-effort: missing files are ignored.
func PurgeTempFile(tempDir string) error {
	entries, err := os.ReadDir(tempDir)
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
		os.Remove(filepath.Join(tempDir, e.Name()))
	}
	return nil
}

// AppendPrunedLog appends one line to pruned.log. Used by temp-sweeper and
// other jobs (spec §5.2).
func AppendPrunedLog(historyDir, artifact, comment string) error {
	logPath := filepath.Join(historyDir, "pruned.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s  \"%s\"\n", nowTimestamp(), artifact, comment)
	return nil
}
