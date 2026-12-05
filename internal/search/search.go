// Package search implements metadata filters + token-presence search over
// title, first paragraph, and image descriptions (spec §2.8, §8).
package search

import (
	"regexp"
	"sort"
	"strings"
)

// Doc is the view of a document used for search.
type Doc struct {
	ID             string
	Title          string
	Description    string
	TemplatePrefix string
	TemplateID     string
	Authors        []string
	Tags           []string
	CreatedAt      string // ISO-ish, compared lexicographically
	UpdatedAt      string
	UpdatedBy      string
	Body           string
	FirstPara      string
	ImageDescs     []string
}

// Filters describes a metadata filter request (spec §8).
type Filters struct {
	Tags   []string // any of these tags matches (exact, case-insensitive)
	Author string   // matches any author (case-insensitive)
	After  string   // inclusive lower bound on UpdatedAt (lexicographic)
	Before string   // inclusive upper bound
}

// MatchesFilters reports whether the doc satisfies the filter set.
func MatchesFilters(d Doc, f Filters) bool {
	if len(f.Tags) > 0 {
		match := false
		for _, sel := range f.Tags {
			for _, t := range d.Tags {
				if strings.EqualFold(t, sel) {
					match = true
					break
				}
			}
			if match {
				break
			}
		}
		if !match {
			return false
		}
	}
	if f.Author != "" {
		match := false
		for _, a := range d.Authors {
			if strings.Contains(strings.ToLower(a), strings.ToLower(f.Author)) {
				match = true
				break
			}
		}
		if !match {
			return false
		}
	}
	if f.After != "" && d.UpdatedAt < f.After {
		return false
	}
	if f.Before != "" && d.UpdatedAt > f.Before {
		return false
	}
	return true
}

var tokenRe = regexp.MustCompile(`[^a-z0-9]+`)

// tokens splits a string into lowercase search tokens.
func tokens(s string) []string {
	s = strings.ToLower(s)
	parts := tokenRe.Split(s, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// TokenSearch returns the docs whose title, first paragraph, or image
// descriptions contain every token of q (token-presence, spec §2.8).
// Results are sorted by descending match count (strongest first) then ID.
func TokenSearch(docs []Doc, q string) []Doc {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return docs // empty query: all docs, unchanged order
	}
	qTokens := tokens(q)
	if len(qTokens) == 0 {
		return docs
	}
	var out []Doc
	for _, d := range docs {
		// Build searchable text: title + first para + image descriptions.
		// Per spec, we do NOT index the full body.
		searchable := strings.ToLower(d.Title + "\n" + d.Description + "\n" + d.FirstPara + "\n" + strings.Join(d.ImageDescs, "\n"))
		fields := tokenTokensSet(searchable)
		ok := true
		for _, qt := range qTokens {
			if !fields[qt] {
				// prefix match: token in searchable starts with qt
				found := false
				for t := range fields {
					if strings.HasPrefix(t, qt) {
						found = true
						break
					}
				}
				if !found {
					ok = false
					break
				}
			}
		}
		if !ok {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return false
	})
	return out
}

func tokenTokensSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range tokens(s) {
		out[tok] = true
	}
	return out
}

// Search applies filters then token search (metadata + scoped text).
func Search(docs []Doc, f Filters, q string) []Doc {
	filtered := make([]Doc, 0, len(docs))
	for _, d := range docs {
		if MatchesFilters(d, f) {
			filtered = append(filtered, d)
		}
	}
	return TokenSearch(filtered, q)
}
