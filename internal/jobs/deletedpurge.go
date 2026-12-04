package jobs

import (
	"fmt"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

// DeletedPurge removes trashed documents that have been in the `__DELETED__`
// folder longer than the configured retention window. Deletion time comes
// from the document's meta.json (`deletedAt`); when it is missing or
// unparseable the document is left alone (never purge an unknown age).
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
		meta, err := metadata.Load(folder, nil, "open")
		if err != nil || meta == nil {
			// Missing/unreadable metadata — never purge a document whose
			// deletion time we cannot verify.
			continue
		}
		if meta.DeletedAt == nil {
			continue
		}
		if meta.DeletedAt.After(cutoff) {
			continue
		}
		if _, err := library.PurgeDeleted(j.Library.Root, id); err != nil {
			return fmt.Errorf("purge deleted document %s: %w", id, err)
		}
	}
	return nil
}
