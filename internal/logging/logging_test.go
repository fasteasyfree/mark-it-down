package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseLevel(t *testing.T) {
	for in, want := range map[string]Level{
		"debug":   LevelDebug,
		"info":    LevelInfo,
		"warn":    LevelWarn,
		"error":   LevelError,
		"":        LevelDebug,
		"INFO":    LevelInfo,
		"warning": LevelWarn,
	} {
		got, err := ParseLevel(in)
		if err != nil {
			t.Fatalf("ParseLevel(%q) err: %v", in, err)
		}
		if got != want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
	if _, err := ParseLevel("bogus"); err == nil {
		t.Fatal("expected error for bogus level")
	}
}

func TestLoggerWritesDailyFile(t *testing.T) {
	dir := t.TempDir()
	log := New(dir, "actions", LevelDebug)
	log.Info("document created: %s", "doc-a")
	log.Error("something went wrong")

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 log file, got %d: %v", len(entries), entries)
	}
	name := entries[0].Name()
	if !strings.HasPrefix(name, "actions-") || !strings.HasSuffix(name, ".log") {
		t.Fatalf("unexpected filename %q", name)
	}
	data, _ := os.ReadFile(filepath.Join(dir, name))
	text := string(data)
	if !strings.Contains(text, "document created: doc-a") {
		t.Fatalf("log missing expected line: %s", text)
	}
	if !strings.Contains(text, "[info]") || !strings.Contains(text, "[error]") {
		t.Fatalf("log missing level markers: %s", text)
	}
	if !strings.Contains(text, time.Now().UTC().Format("2006-01-02")) {
		t.Fatalf("filename should carry the date: %s", name)
	}
}

func TestLoggerLevelFiltering(t *testing.T) {
	dir := t.TempDir()
	log := New(dir, "system", LevelWarn) // only warn+error
	log.Info("info line")
	log.Error("error line")

	entries, _ := os.ReadDir(dir)
	data, _ := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	text := string(data)
	if strings.Contains(text, "info line") {
		t.Fatal("info line should be suppressed at warn level")
	}
	if !strings.Contains(text, "error line") {
		t.Fatal("error line should be written")
	}
}

func TestLoggerDailyRotation(t *testing.T) {
	dir := t.TempDir()
	log := New(dir, "system", LevelInfo)
	// pretend two days have passed: write a fake file for an old date
	old := filepath.Join(dir, "system-2020-01-01.log")
	os.WriteFile(old, []byte("old\n"), 0o644)
	log.Info("new line")
	entries, _ := os.ReadDir(dir)
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	if !names["system-2020-01-01.log"] {
		t.Fatal("old file should not be deleted by a log write")
	}
	if len(entries) != 2 {
		t.Fatalf("expected today + old file, got %v", entries)
	}
}

func TestPurgeOlderThan(t *testing.T) {
	dir := t.TempDir()
	log := New(dir, "system", LevelInfo)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	// old file (30 days ago) — should be purged
	oldPath := filepath.Join(dir, "system-2026-11-01.log")
	os.WriteFile(oldPath, []byte("old\n"), 0o644)
	// recent file (2 days ago) — should be kept
	recentPath := filepath.Join(dir, "system-2026-11-30.log")
	os.WriteFile(recentPath, []byte("recent\n"), 0o644)
	// a file from another category — should be kept
	otherPath := filepath.Join(dir, "actions-2026-11-01.log")
	os.WriteFile(otherPath, []byte("other\n"), 0o644)
	// a non-log file — should be kept
	os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o644)

	removed, err := log.PurgeOlderThan(14, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("old file should be removed")
	}
	if _, err := os.Stat(recentPath); err != nil {
		t.Fatal("recent file should remain")
	}
	if _, err := os.Stat(otherPath); err != nil {
		t.Fatal("other category file should remain")
	}
}

func TestPurgeOlderThanMissingDir(t *testing.T) {
	log := New(filepath.Join(t.TempDir(), "does-not-exist"), "system", LevelInfo)
	removed, err := log.PurgeOlderThan(14, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
}

func TestPurgeOlderThanZeroDays(t *testing.T) {
	log := New(t.TempDir(), "system", LevelInfo)
	removed, err := log.PurgeOlderThan(0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0 (disabled)", removed)
	}
}
