package jobs

import (
	"os"
	"path/filepath"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
)

// Scanner walks the library root, pruning empty shard folders (spec §10).
type Scanner struct {
	Library *library.Library
	Every   time.Duration
}

func (s *Scanner) Name() string        { return "scanner" }
func (s *Scanner) Interval() time.Duration { return s.Every }
func (s *Scanner) Run() error {
	ids, err := s.Library.List()
	if err != nil {
		return err
	}
	_ = ids
	pruneEmptyShards(s.Library.Root)
	return nil
}

func pruneEmptyShards(root string) int {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	count := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) != 2 {
			continue
		}
		valid := true
		for _, c := range name {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		sub := filepath.Join(root, name)
		contents, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		if len(contents) == 0 {
			os.Remove(sub)
			count++
		}
	}
	return count
}

// LockReaper releases expired locks (spec §10). When a lock is released by
// expiry, OnRelease is invoked with the document ID so the caller can clear
// the persisted meta.json lock fields.
type LockReaper struct {
	Manager  *locks.Manager
	Every    time.Duration
	OnRelease func(id string)
}

func (j *LockReaper) Name() string        { return "lockReaper" }
func (j *LockReaper) Interval() time.Duration { return j.Every }
func (j *LockReaper) Run() error {
	released := j.Manager.Reaper()
	if j.OnRelease != nil {
		for _, id := range released {
			j.OnRelease(id)
		}
	}
	return nil
}

// TempSweeper purges abandoned temp files past the age threshold (spec §10).
type TempSweeper struct {
	Library *library.Library
	MaxAge  time.Duration
	Every   time.Duration
}

func (j *TempSweeper) Name() string        { return "tempSweeper" }
func (j *TempSweeper) Interval() time.Duration { return j.Every }
func (j *TempSweeper) Run() error {
	ids, err := j.Library.List()
	if err != nil {
		return err
	}
	for _, id := range ids {
		tmpDir, err := j.Library.TempDir(id)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				continue
			}
			age := time.Since(fi.ModTime())
			if age <= j.MaxAge {
				continue
			}
			os.Remove(filepath.Join(tmpDir, e.Name()))
		}
	}
	return nil
}

// ImageCleanup removes unreferenced images (spec §10, §5.3).
type ImageCleanup struct {
	Library  *library.Library
	Every    time.Duration
	Cleanup  func(imagesDir, currentBody string) ([]string, error)
}

func (j *ImageCleanup) Name() string        { return "imageCleanup" }
func (j *ImageCleanup) Interval() time.Duration { return j.Every }
func (j *ImageCleanup) Run() error {
	ids, err := j.Library.List()
	if err != nil {
		return err
	}
	for _, id := range ids {
		folder, err := library.ResolveExisting(j.Library.Root, id)
		if err != nil {
			continue
		}
		imagesDir := filepath.Join(folder, "images")
		body, err := j.Library.Read(id)
		if err != nil {
			continue
		}
		if j.Cleanup != nil {
			j.Cleanup(imagesDir, body)
		}
	}
	return nil
}

// Reconciler surfaces external metadata changes; the actual cache update is
// injected via OnChange (spec §10).
type Reconciler struct {
	Library *library.Library
	Every   time.Duration
	OnChange func(id string)
}

func (j *Reconciler) Name() string        { return "reconciler" }
func (j *Reconciler) Interval() time.Duration { return j.Every }
func (j *Reconciler) Run() error {
	ids, err := j.Library.List()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if j.OnChange != nil {
			j.OnChange(id)
		}
	}
	return nil
}

// CacheRebuilder is a stub for a full cache rebuild.
type CacheRebuilder struct {
	Every    time.Duration
	OnRebuild func()
}

func (j *CacheRebuilder) Name() string        { return "cacheRebuilder" }
func (j *CacheRebuilder) Interval() time.Duration { return j.Every }
func (j *CacheRebuilder) Run() error {
	if j.OnRebuild != nil {
		j.OnRebuild()
	}
	return nil
}
