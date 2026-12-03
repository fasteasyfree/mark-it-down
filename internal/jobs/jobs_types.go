package jobs

import (
	"os"
	"path/filepath"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/logging"
	"github.com/mark-it-down/mark-it-down/internal/supplementary"
	"github.com/mark-it-down/mark-it-down/internal/versioning"
)

// Scanner walks the library root, pruning empty shard folders (spec §10).
type Scanner struct {
	Library *library.Library
	Live    *Live
}

func (s *Scanner) Name() string        { return "scanner" }
func (s *Scanner) Interval() time.Duration { return s.Live.GetInterval("scanner") }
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
	Live     *Live
	OnRelease func(id string)
}

func (j *LockReaper) Name() string     { return "lockReaper" }
func (j *LockReaper) Interval() time.Duration { return j.Live.GetInterval("lockReaper") }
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
	Live    *Live
}

func (j *TempSweeper) Name() string     { return "tempSweeper" }
func (j *TempSweeper) Interval() time.Duration { return j.Live.GetInterval("tempSweeper") }
func (j *TempSweeper) Run() error {
	maxAge := j.Live.TempMaxAge()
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
			if age <= maxAge {
				continue
			}
			os.Remove(filepath.Join(tmpDir, e.Name()))
		}
	}
	return nil
}

// ImageCleanup removes unreferenced images (spec §10, §5.3). It also removes
// supplementary files that are not referenced by ANY markdown version
// (current + historical). Both checks consider every markdown body (current
// and historical) so a file referenced by an older version is never pruned.
type ImageCleanup struct {
	Library  *library.Library
	Live     *Live
	Cleanup  func(imagesDir string, bodies []string) ([]string, error)
}

func (j *ImageCleanup) Name() string     { return "imageCleanup" }
func (j *ImageCleanup) Interval() time.Duration { return j.Live.GetInterval("imageCleanup") }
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
		// Collect the current body + every historical version so files
		// referenced by any version are never pruned.
		bodies := []string{body}
		snaps, _ := versioning.Snapshots(filepath.Join(folder, "history"))
		for _, ts := range snaps {
			if snap, err := versioning.ReadSnapshot(filepath.Join(folder, "history"), ts); err == nil {
				bodies = append(bodies, snap)
			}
		}
		if j.Cleanup != nil {
			j.Cleanup(imagesDir, bodies)
		}
		// Supplementary files: remove any not referenced by any markdown
		// version (current + historical).
		supDir := filepath.Join(folder, "supplementary")
		supplementary.Cleanup(supDir, bodies)
	}
	return nil
}

// Reconciler surfaces external metadata changes; the actual cache update is
// injected via OnChange (spec §10).
type Reconciler struct {
	Library  *library.Library
	Live     *Live
	OnChange func(id string)
}

func (j *Reconciler) Name() string     { return "reconciler" }
func (j *Reconciler) Interval() time.Duration { return j.Live.GetInterval("reconciler") }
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
	Live      *Live
	OnRebuild func()
}

func (j *CacheRebuilder) Name() string     { return "cacheRebuilder" }
func (j *CacheRebuilder) Interval() time.Duration { return j.Live.GetInterval("cacheRebuilder") }
func (j *CacheRebuilder) Run() error {
	if j.OnRebuild != nil {
		j.OnRebuild()
	}
	return nil
}

// LogPurging deletes log files older than the configured retention window.
type LogPurging struct {
	SystemLog  *logging.Logger
	ActionsLog *logging.Logger
	Live       *Live
}

func (j *LogPurging) Name() string     { return "logPurging" }
func (j *LogPurging) Interval() time.Duration { return j.Live.GetInterval("logPurging") }
func (j *LogPurging) Run() error {
	days := j.Live.LogRetentionDays()
	if j.SystemLog != nil {
		if _, err := j.SystemLog.PurgeOlderThan(days, time.Now()); err != nil {
			return err
		}
	}
	if j.ActionsLog != nil {
		if _, err := j.ActionsLog.PurgeOlderThan(days, time.Now()); err != nil {
			return err
		}
	}
	return nil
}
