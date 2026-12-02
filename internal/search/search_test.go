package search

import (
	"testing"
)

func sampleDocs() []Doc {
	return []Doc{
		{ID: "doc-a", Title: "Onboarding Guide", Tags: []string{"onboarding"}, UpdatedAt: "2026-01-10T00:00:00Z", FirstPara: "Welcome to the team", ImageDescs: []string{"cover photo"}},
		{ID: "doc-b", Title: "Project Plan", Tags: []string{"projects"}, UpdatedAt: "2026-01-20T00:00:00Z", FirstPara: "Timeline and milestones", ImageDescs: []string{"diagram"}},
		{ID: "doc-c", Title: "Random Notes", Tags: []string{"notes"}, UpdatedAt: "2026-02-01T00:00:00Z", FirstPara: "Just ideas"},
	}
}

func TestFilterByTag(t *testing.T) {
	got := Search(sampleDocs(), Filters{Tags: []string{"onboarding"}}, "")
	if len(got) != 1 || got[0].ID != "doc-a" {
		t.Fatalf("got %v", got)
	}
}

func TestFilterByDateRange(t *testing.T) {
	got := Search(sampleDocs(), Filters{After: "2026-01-15", Before: "2026-02-01"}, "")
	if len(got) != 1 || got[0].ID != "doc-b" {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchTitle(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "onboarding")
	if len(got) != 1 || got[0].ID != "doc-a" {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchFirstParagraph(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "timeline")
	if len(got) != 1 || got[0].ID != "doc-b" {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchImageDescription(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "cover")
	if len(got) != 1 || got[0].ID != "doc-a" {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchEmptyQuery(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "")
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchNoMatch(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "nonexistent")
	if len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestTokenSearchPrefix(t *testing.T) {
	got := Search(sampleDocs(), Filters{}, "onbo")
	if len(got) != 1 || got[0].ID != "doc-a" {
		t.Fatalf("got %v", got)
	}
}

func TestAuthorFilter(t *testing.T) {
	docs := sampleDocs()
	docs[0].Authors = []string{"alice", "bob"}
	docs[1].Authors = []string{"carol"}
	got := Search(docs, Filters{Author: "alice"}, "")
	if len(got) != 1 || got[0].ID != "doc-a" {
		t.Fatalf("got %v", got)
	}
}

func TestFilterByMultipleTags(t *testing.T) {
	got := Search(sampleDocs(), Filters{Tags: []string{"onboarding", "projects"}}, "")
	if len(got) != 2 {
		t.Fatalf("expected 2 docs (union), got %v", got)
	}
	got = Search(sampleDocs(), Filters{Tags: []string{"onboarding", "notes"}}, "")
	if len(got) != 2 {
		t.Fatalf("expected 2 docs (union), got %v", got)
	}
}
