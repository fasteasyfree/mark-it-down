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

// --- Round 2 review item 10: Unicode/CJK search ---

func TestTokenSearchUnicode(t *testing.T) {
	docs := []Doc{
		{ID: "a", Title: "On-Call Playbook", FirstPara: "escalation procedures for weekends"},
		{ID: "b", Title: "技術文档", FirstPara: "部署指南と運用"},
		{ID: "c", Title: "Release Notes", Description: "Unicode 対応の検索"},
	}
	cases := []struct {
		q    string
		want []string
	}{
		{"playbook", []string{"a"}}, // Latin unchanged
		{"PLAYBOOK", []string{"a"}}, // case-insensitive
		{"技術", []string{"b"}},       // CJK bigram prefix of run
		{"術文", []string{"b"}},       // interior bigram
		{"文", []string{"b"}},        // single char
		{"部署", []string{"b"}},       // kana-adjacent hanzi
		{"検索", []string{"c"}},       // bigram inside mixed text
		{"检索", nil},                 // simplified glyphs do not match Japanese forms
		{"対応", []string{"c"}},
		{"xyz123", nil},       // no match
		{"文档", []string{"b"}}, // trailing bigram of the title run
	}
	for _, tc := range cases {
		got := TokenSearch(docs, tc.q)
		ids := make([]string, 0, len(got))
		for _, d := range got {
			ids = append(ids, d.ID)
		}
		if len(ids) != len(tc.want) {
			t.Fatalf("q=%q: got %v, want %v", tc.q, ids, tc.want)
		}
		for i := range ids {
			if ids[i] != tc.want[i] {
				t.Fatalf("q=%q: got %v, want %v", tc.q, ids, tc.want)
			}
		}
	}
}

// Latin tokenisation must behave exactly as before (regression guard).
func TestTokenSearchLatinRegression(t *testing.T) {
	docs := []Doc{{ID: "x", Title: "Meeting notes", FirstPara: "weekly sync agenda"}}
	for _, q := range []string{"meeting", "notes", "sync", "meet", "MEETING"} {
		if got := TokenSearch(docs, q); len(got) != 1 {
			t.Fatalf("q=%q: expected 1 doc", q)
		}
	}
	if got := TokenSearch(docs, "zzz"); len(got) != 0 {
		t.Fatal("expected no match")
	}
}
