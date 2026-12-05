package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/logging"
)

func testLive() *Live {
	return NewLive(map[string]time.Duration{
		"scanner":        time.Hour,
		"lockReaper":     time.Hour,
		"tempSweeper":    time.Hour,
		"linkCleanup":    time.Hour,
		"cacheRebuilder": time.Hour,
		"logPurging":     time.Hour,
	}, 24*time.Hour, 14, 30, "import")
}

func TestScannerPruneEmptyShards(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "ab"), 0o755)             // empty shard
	os.MkdirAll(filepath.Join(root, "ab", "some-doc"), 0o755) // non-empty
	os.MkdirAll(filepath.Join(root, "cd"), 0o755)             // empty shard
	lib, _ := library.New(root)
	s := &Scanner{Library: lib, Live: testLive()}
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "ab")); err != nil {
		t.Fatal("non-empty shard should remain")
	}
	if _, err := os.Stat(filepath.Join(root, "cd")); !os.IsNotExist(err) {
		t.Fatal("empty shard should be removed")
	}
}

func TestLockReaper(t *testing.T) {
	m := locks.New(30*time.Minute, 5*time.Minute)
	lock := &locks.Lock{
		LockedBy:      "alice",
		LockedAt:      time.Now().UTC().Add(-40 * time.Minute),
		LockExpiresAt: time.Now().UTC().Add(-10 * time.Minute),
	}
	m.InjectForTesting("doc-a", lock)
	j := &LockReaper{Manager: m, Live: testLive()}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if m.Current("doc-a") != nil {
		t.Fatal("expired lock should be reaped")
	}
}

func TestTempSweeperPrunesAbandoned(t *testing.T) {
	root := t.TempDir()
	lib, _ := library.New(root)
	id, _ := lib.Create("sweep-doc", "x")
	tmpDir, _ := lib.TempDir(id)
	// old temp file
	oldPath := filepath.Join(tmpDir, "20260101-010101-temp.md")
	os.WriteFile(oldPath, []byte("old"), 0o644)
	oldTime := time.Now().Add(-48 * time.Hour)
	os.Chtimes(oldPath, oldTime, oldTime)
	// fresh temp file
	freshPath := filepath.Join(tmpDir, "20260105-010101-temp.md")
	os.WriteFile(freshPath, []byte("fresh"), 0o644)
	j := &TempSweeper{Library: lib, Live: testLive()}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("old temp file should be pruned")
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatal("fresh temp file should remain")
	}
}

func TestLinkCleanupWiring(t *testing.T) {
	root := t.TempDir()
	lib, _ := library.New(root)
	id, _ := lib.Create("img-doc", "x")
	folder, _ := library.ResolveExisting(root, id)
	imagesDir := filepath.Join(folder, "images")
	os.MkdirAll(imagesDir, 0o755)
	os.WriteFile(filepath.Join(imagesDir, "img-a.png"), []byte("x"), 0o644)
	j := &LinkCleanup{
		Library: lib,
		Live:    testLive(),
		Cleanup: func(imagesDir string, bodies []string) ([]string, error) {
			if len(bodies) == 0 {
				t.Error("expected at least one body (the current one)")
			}
			return []string{"img-a"}, nil
		},
	}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
}

// Round 2 review item 11: the scanner prunes multibyte (CJK) shards too.
func TestPruneEmptyShardsMultibyte(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "日本"), 0o755) // empty CJK shard
	os.MkdirAll(filepath.Join(root, "ab", "doc"), 0o755)
	if n := pruneEmptyShards(root); n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(root, "日本")); !os.IsNotExist(err) {
		t.Fatal("CJK shard not pruned")
	}
	if _, err := os.Stat(filepath.Join(root, "ab")); err != nil {
		t.Fatal("non-empty shard pruned")
	}
}

// Job-level wiring test for LogPurging (the delegated PurgeOlderThan is
// well tested in the logging package; this covers the job itself).
// Purging keys off the date in the filename, so plant an old-dated file.
func TestLogPurgingJob(t *testing.T) {
	dir := t.TempDir()
	sysLog := logging.New(dir, "system", logging.LevelInfo)
	sysLog.Info("today line")
	os.WriteFile(filepath.Join(dir, "system-2020-01-01.log"), []byte("ancient\n"), 0o644)
	live := NewLive(map[string]time.Duration{"logPurging": time.Hour}, time.Hour, 14, 30, "import")
	j := &LogPurging{SystemLog: sysLog, ActionsLog: nil, Live: live}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "system-2020-01-01.log")); !os.IsNotExist(err) {
		t.Fatal("ancient log not purged")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected only today's log to remain, got %d entries", len(entries))
	}
}

func mustReadDir(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
