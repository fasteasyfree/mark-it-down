// Package tags implements system tags and mandatory tags.
//
// System tags live in a plain-text file (one tag per line) and are
// pre-populated into the system — they are available for selection as
// suggestions but are not required on any document. Mandatory tags are
// configured (config.json) and must be present on a document for the
// commit/tag updates to be accepted.
package tags

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

// Registry holds the live system-tag and mandatory-tag sets. It is safe for
// concurrent use.
type Registry struct {
	mu        sync.RWMutex
	system    []string
	mandatory []string
	source    string // absolute path of the tags.txt file (for diagnostics)
}

// New creates an empty registry.
func New() *Registry { return &Registry{} }

// LoadSystemFile loads one-tag-per-line content from path and merges it into
// the registry's system tags (replacing the previous set). A missing file is
// not an error — it yields an empty system-tag set.
func (r *Registry) LoadSystemFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			r.mu.Lock()
			r.system = nil
			r.source = path
			r.mu.Unlock()
			return nil
		}
		return fmt.Errorf("read tags.txt: %w", err)
	}
	r.mu.Lock()
	r.system = parseLines(string(data))
	r.source = path
	r.mu.Unlock()
	return nil
}

// SetSystem replaces the system-tag set (values are normalized + deduped).
func (r *Registry) SetSystem(tags []string) error {
	r.mu.Lock()
	r.system = parseLines(strings.Join(tags, "\n"))
	r.mu.Unlock()
	return nil
}

// SetMandatory replaces the mandatory-tag set (values are normalized + deduped).
func (r *Registry) SetMandatory(tags []string) error {
	r.mu.Lock()
	r.mandatory = parseLines(strings.Join(tags, "\n"))
	r.mu.Unlock()
	return nil
}

// SystemTags returns the current system tags.
func (r *Registry) SystemTags() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.system))
	copy(out, r.system)
	return out
}

// MandatoryTags returns the current mandatory tags.
func (r *Registry) MandatoryTags() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.mandatory))
	copy(out, r.mandatory)
	return out
}

// MissingMandatory returns the mandatory tags absent from tags.
func (r *Registry) MissingMandatory(tags []string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	present := map[string]bool{}
	for _, t := range tags {
		present[strings.ToLower(strings.TrimSpace(t))] = true
	}
	var missing []string
	for _, m := range r.mandatory {
		if !present[m] {
			missing = append(missing, m)
		}
	}
	return missing
}

// ExistingTags returns the union of system + mandatory + the tags present on
// the given documents (already normalized), deduplicated and sorted.
func (r *Registry) ExistingTags(docTags [][]string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	add := func(tag string) {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || seen[tag] {
			return
		}
		seen[tag] = true
		out = append(out, tag)
	}
	for _, t := range r.system {
		add(t)
	}
	for _, t := range r.mandatory {
		add(t)
	}
	for _, doc := range docTags {
		for _, t := range doc {
			add(t)
		}
	}
	sort.Strings(out)
	return out
}

// Suggestions returns tags (system + mandatory + library tags) whose value
// contains prefix (case-insensitive, substring match), excluding tags the
// user has already chosen (committed + pending). Returns at most `limit`
// suggestions, sorted alphabetically.
func (r *Registry) Suggestions(prefix string, docTags [][]string, chosen []string, limit int) []string {
	r.mu.RLock()
	system := make([]string, len(r.system))
	copy(system, r.system)
	mandatory := make([]string, len(r.mandatory))
	copy(mandatory, r.mandatory)
	r.mu.RUnlock()

	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil
	}
	chosenSet := map[string]bool{}
	for _, t := range chosen {
		chosenSet[strings.ToLower(strings.TrimSpace(t))] = true
	}
	seen := map[string]bool{}
	var pool []string
	add := func(tag string) {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || chosenSet[tag] || seen[tag] {
			return
		}
		seen[tag] = true
		pool = append(pool, tag)
	}
	for _, t := range system {
		add(t)
	}
	for _, t := range mandatory {
		add(t)
	}
	for _, doc := range docTags {
		for _, t := range doc {
			add(t)
		}
	}
	needle := strings.ToLower(prefix)
	var out []string
	for _, t := range pool {
		if strings.Contains(t, needle) {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func parseLines(raw string) []string {
	lines := strings.Split(raw, "\n")
	seen := map[string]bool{}
	var out []string
	for _, l := range lines {
		tag := strings.ToLower(strings.TrimSpace(l))
		tag = strings.Trim(tag, `"'`)
		if tag == "" {
			continue
		}
		// Drop comment lines (one tag per line, `#` starts a comment).
		if strings.HasPrefix(tag, "#") {
			continue
		}
		// Drop anything with path separators or other non-tag characters.
		tag = strings.Join(strings.Fields(tag), "-")
		if strings.ContainsAny(tag, `/\:*?"<>|`) {
			continue
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	return out
}
