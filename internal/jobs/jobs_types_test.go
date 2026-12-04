package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
)

func testLive() *Live {
	return NewLive(map[string]time.Duration{
		"scanner":      time.Hour,
		"lockReaper":   time.Hour,
		"tempSweeper":  time.Hour,
		"linkCleanup": time.Hour,
		"reconciler":   time.Hour,
		"cacheRebuilder": time.Hour,
		"logPurging":   time.Hour,
	}, 24*time.Hour, 14, 30, "import")
}

func TestScannerPruneEmptyShards(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "ab"), 0o755) // empty shard
	os.MkdirAll(filepath.Join(root, "ab", "some-doc"), 0o755) // non-empty
	os.MkdirAll(filepath.Join(root, "cd"), 0o755) // empty shard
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
		LockedBy:     "alice",
		LockedAt:     time.Now().UTC().Add(-40 * time.Minute),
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

func TestReconcilerOnChange(t *testing.T) {
	root := t.TempDir()
	lib, _ := library.New(root)
	lib.Create("doc-a", "x")
	seen := []string{}
	j := &Reconciler{
		Library: lib,
		Live:    testLive(),
		OnChange: func(id string) { seen = append(seen, id) },
	}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range seen {
		if id == "doc-a" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected doc-a in %v", seen)
	}
}

func TestCacheRebuilder(t *testing.T) {
	called := 0
	j := &CacheRebuilder{Live: testLive(), OnRebuild: func() { called++ }}
	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("called = %d", called)
	}
}
