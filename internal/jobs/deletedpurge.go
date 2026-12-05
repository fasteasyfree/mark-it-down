package jobs

import (
	"fmt"
	"os"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

// DeletedPurge removes trashed documents that have been in the `__DELETED__`
// folder longer than the configured retention window. Deletion time comes
// from the document's meta.json (`deletedAt`); when it is missing or the
// metadata is unreadable the folder's modification time is used as a
// fallback (a moved folder's mtime is at-or-before the true deletion time,
// so this can only overestimate age, never underestimate it).
type DeletedPurge struct {
	Library *library.Library
	Live    *Live
}

func (j *DeletedPurge) Name() string            { return "deletedPurge" }
func (j *DeletedPurge) Interval() time.Duration { return j.Live.GetInterval("deletedPurge") }

func (j *DeletedPurge) Run() error {
	if j.Library == nil || j.Live == nil {
		return nil
	}
	ids, err := library.ListDeleted(j.Library.Root)
	if err != nil {
		return err
	}
	cutoff := time.Now().UTC().Add(-time.Duration(j.Live.DeletedRetentionDays()) * 24 * time.Hour)
	for _, id := range ids {
		folder, err := library.ResolveTrashExisting(j.Library.Root, id)
		if err != nil {
			continue
		}
		deletedAt, ok := time.Time{}, false
		if meta, err := metadata.LoadTolerant(folder); err == nil && meta.DeletedAt != nil {
			deletedAt, ok = *meta.DeletedAt, true
		} else if fi, ferr := os.Stat(folder); ferr == nil {
			deletedAt, ok = fi.ModTime().UTC(), true
		}
		if !ok || deletedAt.After(cutoff) {
			continue
		}
		if _, err := library.PurgeDeleted(j.Library.Root, id); err != nil {
			return fmt.Errorf("purge deleted document %s: %w", id, err)
		}
	}
	return nil
}
