// handlers_tags.go implements the /api/tags endpoint (system tags + mandatory
// tags + library tags, for the suggestion dropdown) and the mandatory-tag
// validation used by tag updates and commits.
package api

import (
	"net/http"
	"sort"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

// listTags handles GET /api/tags.
func (h *Handlers) listTags(w http.ResponseWriter, r *http.Request) {
	system := []string{}
	mandatory := []string{}
	if h.Deps.Tags != nil {
		system = h.Deps.Tags.SystemTags()
		mandatory = h.Deps.Tags.MandatoryTags()
	}
	existing := h.existingTags()
	writeJSON(w, http.StatusOK, map[string]any{
		"systemTags":        system,
		"mandatoryTags":     mandatory,
		"existingTags":      existing,
		"suggestionsSource": existing, // union of system/mandatory/library tags
	})
}

// existingTags collects the union of tags from all library documents (plus
// system + mandatory tags from the registry).
func (h *Handlers) existingTags() []string {
	ids, err := h.Library.List()
	if err != nil {
		return nil
	}
	var docTags [][]string
	for _, id := range ids {
		folder, err := library.ResolveExisting(h.Library.Root, id)
		if err != nil {
			continue
		}
		// Tolerant load: tag suggestions are a read-only path and must not
		// hide documents whose tags predate a policy change.
		meta, err := metadata.LoadTolerant(folder)
		if err != nil {
			continue
		}
		if len(meta.Tags) > 0 {
			docTags = append(docTags, meta.Tags)
		}
	}
	if h.Deps.Tags != nil {
		return h.Deps.Tags.ExistingTags(docTags)
	}
	// fallback union (no registry)
	seen := map[string]bool{}
	var out []string
	for _, doc := range docTags {
		for _, t := range doc {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// mandatoryError returns an error if the given tag set is missing mandatory
// tags, or nil when the document passes.
func (h *Handlers) mandatoryError(tags []string) error {
	if h.Deps.Tags == nil {
		return nil
	}
	missing := h.Deps.Tags.MissingMandatory(tags)
	if len(missing) == 0 {
		return nil
	}
	return &MandatoryTagError{Missing: missing}
}

// MandatoryTagError is returned when a document is missing mandatory tags.
type MandatoryTagError struct {
	Missing []string
}

func (e *MandatoryTagError) Error() string {
	return "missing required tags: " + joinComma(e.Missing)
}

func joinComma(s []string) string {
	if len(s) == 0 {
		return ""
	}
	out := s[0]
	for _, x := range s[1:] {
		out += ", " + x
	}
	return out
}
