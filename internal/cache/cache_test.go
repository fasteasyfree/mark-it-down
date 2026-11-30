package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func tempCache(t *testing.T) *Cache {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "cache.db")
	c, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestPutAndGet(t *testing.T) {
	c := tempCache(t)
	e := Entry{ID: "doc-a", Title: "Doc A", Tags: []string{"tag1", "tag2"}, Status: "published", VersionCount: 3}
	if err := c.Put(e); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get("doc-a")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Title != "Doc A" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Tags) != 2 {
		t.Fatalf("tags = %v", got.Tags)
	}
}

func TestGetMissing(t *testing.T) {
	c := tempCache(t)
	got, err := c.Get("nope")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("expected nil, got %+v", got)
	}
}

func TestPutOverwrite(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-a", Title: "before", Tags: []string{"a"}})
	c.Put(Entry{ID: "doc-a", Title: "after", Tags: []string{"b"}})
	got, _ := c.Get("doc-a")
	if got.Title != "after" {
		t.Fatalf("title = %q", got.Title)
	}
	got2, _ := c.Get("doc-a")
	if len(got2.Tags) != 1 || got2.Tags[0] != "b" {
		t.Fatalf("tags = %v", got2.Tags)
	}
}

func TestByTag(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-a", Tags: []string{"onboarding"}})
	c.Put(Entry{ID: "doc-b", Tags: []string{"onboarding", "projects"}})
	c.Put(Entry{ID: "doc-c", Tags: []string{"other"}})
	ids, err := c.ByTag("onboarding")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v", ids)
	}
}

func TestDelete(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-a", Tags: []string{"x"}})
	if err := c.Delete("doc-a"); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Get("doc-a")
	if got != nil {
		t.Fatal("expected cache miss")
	}
}

func TestList(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-b"})
	c.Put(Entry{ID: "doc-a"})
	ids, _ := c.List()
	if len(ids) != 2 || ids[0] != "doc-a" || ids[1] != "doc-b" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestPurgeAll(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-a"})
	c.Put(Entry{ID: "doc-b"})
	c.PurgeAll()
	n, _ := c.Count()
	if n != 0 {
		t.Fatalf("count = %d", n)
	}
}

func TestCount(t *testing.T) {
	c := tempCache(t)
	c.Put(Entry{ID: "doc-a"})
	c.Put(Entry{ID: "doc-b"})
	n, _ := c.Count()
	if n != 2 {
		t.Fatalf("count = %d", n)
	}
}

func TestOpenCreatesDirectory(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "nested", "sub", "cache.db")
	c, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatal("db not created")
	}
}
