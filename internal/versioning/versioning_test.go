package versioning

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tempHistory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCommit(t *testing.T) {
	dir := tempHistory(t)
	ts, err := Commit(dir, "doc", "content", "domain\\user", "initial commit")
	if err != nil {
		t.Fatal(err)
	}
	if ts == "" {
		t.Fatal("empty timestamp")
	}
	if _, err := os.Stat(filepath.Join(dir, ts+".md")); err != nil {
		t.Fatal("snapshot missing")
	}
	rec, err := ReadRecord(dir, ts)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.Author != "domain\\user" || rec.Comment != "initial commit" {
		t.Fatalf("bad record: %+v", rec)
	}
}

func TestCommitRequiresComment(t *testing.T) {
	dir := tempHistory(t)
	if _, err := Commit(dir, "doc", "x", "u", "  "); err == nil {
		t.Fatal("expected error for empty comment")
	}
}

func TestCommitSameSecondDisambiguation(t *testing.T) {
	dir := tempHistory(t)
	// simulate identical timestamps by forcing fixed clock
	fixed := time.Date(2026, 1, 5, 11, 11, 11, 0, time.UTC)
	orig := timeNow
	timeNow = func() time.Time { return fixed }
	defer func() { timeNow = orig }()
	ts1, _ := Commit(dir, "doc", "a", "u", "c1")
	ts2, _ := Commit(dir, "doc", "b", "u", "c2")
	if ts1 == ts2 {
		t.Fatalf("expected distinct timestamps, got %q twice", ts1)
	}
	if _, err := os.Stat(filepath.Join(dir, ts1+".md")); err != nil {
		t.Fatal("first snapshot missing")
	}
	if _, err := os.Stat(filepath.Join(dir, ts2+".md")); err != nil {
		t.Fatal("second snapshot missing")
	}
}

func TestSnapshotsSorted(t *testing.T) {
	dir := tempHistory(t)
	// inject snapshots directly
	for _, ts := range []string{"20260105-110000", "20260105-110100", "20260105-110200"} {
		os.WriteFile(filepath.Join(dir, ts+".md"), []byte("x"), 0o644)
	}
	snaps, err := Snapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 3 {
		t.Fatalf("got %v", snaps)
	}
	if snaps[0] != "20260105-110000" {
		t.Fatalf("not sorted: %v", snaps)
	}
}

// Disambiguated same-second snapshots must sort numerically: "-10" after
// "-2", not before it (string sort would invert these).
func TestSnapshotsNumericDisambiguationSort(t *testing.T) {
	dir := tempHistory(t)
	for _, ts := range []string{"20260105-110000-10", "20260105-110000-2", "20260105-110000"} {
		os.WriteFile(filepath.Join(dir, ts+".md"), []byte("x"), 0o644)
	}
	snaps, err := Snapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"20260105-110000", "20260105-110000-2", "20260105-110000-10"}
	if len(snaps) != len(want) {
		t.Fatalf("got %v, want %v", snaps, want)
	}
	for i := range want {
		if snaps[i] != want[i] {
			t.Fatalf("got %v, want %v", snaps, want)
		}
	}
}

// Prune must return the list of removed timestamps, oldest first.
func TestPruneReturnsRemovedList(t *testing.T) {
	dir := tempHistory(t)
	for _, ts := range []string{"20260101-100000", "20260102-100000", "20260103-100000"} {
		os.WriteFile(filepath.Join(dir, ts+".md"), []byte("x"), 0o644)
	}
	removed, err := Prune(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 || removed[0] != "20260101-100000" || removed[1] != "20260102-100000" {
		t.Fatalf("removed = %v", removed)
	}
}

func TestPrune(t *testing.T) {
	dir := tempHistory(t)
	for _, ts := range []string{"20260101-100000", "20260102-100000", "20260103-100000", "20260104-100000"} {
		os.WriteFile(filepath.Join(dir, ts+".md"), []byte("x"), 0o644)
		os.WriteFile(filepath.Join(dir, ts+".json"), []byte(`{"timestamp":"`+ts+`","author":"u","comment":"c"}`), 0o644)
	}
	if _, err := Prune(dir, 2); err != nil {
		t.Fatal(err)
	}
	snaps, _ := Snapshots(dir)
	if len(snaps) != 2 {
		t.Fatalf("expected 2 snapshots, got %v", snaps)
	}
	// newest two kept
	if snaps[0] != "20260103-100000" || snaps[1] != "20260104-100000" {
		t.Fatalf("kept wrong snapshots: %v", snaps)
	}
	// pruned.log appended
	logData, err := os.ReadFile(filepath.Join(dir, "pruned.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logData), "20260101-100000") {
		t.Fatalf("expected pruned line for 20260101-100000, got:\n%s", logData)
	}
}

func TestPruneNoOp(t *testing.T) {
	dir := tempHistory(t)
	os.WriteFile(filepath.Join(dir, "20260101-100000.md"), []byte("x"), 0o644)
	if _, err := Prune(dir, 5); err != nil {
		t.Fatal(err)
	}
	snaps, _ := Snapshots(dir)
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot, got %v", snaps)
	}
}

func TestRestore(t *testing.T) {
	dir := tempHistory(t)
	current := filepath.Join(dir, "current.md")
	os.WriteFile(filepath.Join(dir, "20260101-100000.md"), []byte("old content"), 0o644)
	// fake an existing current.md
	os.WriteFile(current, []byte("current"), 0o644)
	_, err := Restore(dir, current, "20260101-100000", "u", "restored")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(current)
	if string(got) != "old content" {
		t.Fatalf("restored content = %q", got)
	}
	// history grew by 1 (the restore committed a new version)
	snaps, _ := Snapshots(dir)
	if len(snaps) != 2 {
		t.Fatalf("expected 2 snapshots after restore, got %v", snaps)
	}
}

func TestRestoreMissing(t *testing.T) {
	dir := tempHistory(t)
	if _, err := Restore(dir, filepath.Join(dir, "c.md"), "nope", "u", "x"); err == nil {
		t.Fatal("expected error for missing snapshot")
	}
}

func TestPurgeTempFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a-temp.md"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "b-temp.json"), []byte("x"), 0o644)
	if err := PurgeTempFile(dir); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("expected empty, got %v", entries)
	}
}

func TestAppendPrunedLog(t *testing.T) {
	dir := t.TempDir()
	if err := AppendPrunedLog(dir, "history/old.md", "old comment"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "pruned.log"))
	if !strings.Contains(string(data), "history/old.md") {
		t.Fatalf("log missing artifact: %s", data)
	}
	if !strings.Contains(string(data), "old comment") {
		t.Fatalf("log missing comment: %s", data)
	}
}

// Timestamps derived from URLs must never escape the history directory.
func TestReadSnapshotRejectsTraversal(t *testing.T) {
	dir := tempHistory(t)
	os.WriteFile(filepath.Join(dir, "20260101-100000.md"), []byte("x"), 0o644)
	if _, err := ReadSnapshot(dir, "../../secret"); err == nil {
		t.Fatal("expected error for traversal ts")
	}
	if _, err := ReadRecord(dir, "..%2f..%2fetc"); err == nil {
		t.Fatal("expected error for traversal ts")
	}
}
