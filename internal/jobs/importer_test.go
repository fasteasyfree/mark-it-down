package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/logging"
)

func TestImporterImportsCSV(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	os.WriteFile(filepath.Join(importDir, "report.csv"), []byte("Name,Role\nAlice,Engineer\n"), 0o644)

	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, importDir)
	log := logging.New(t.TempDir(), "system", logging.LevelInfo)
	j := &Importer{Library: lib, Live: live, Logger: log, TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}

	// document created
	if _, err := lib.Read("report"); err != nil {
		t.Fatalf("expected document to be created: %v", err)
	}
	// meta.json written
	if _, err := os.Stat(filepath.Join(lib.Root, "re", "report", "meta.json")); err != nil {
		t.Fatalf("expected meta.json: %v", err)
	}
	// original file moved to completed/
	if _, err := os.Stat(filepath.Join(importDir, "report.csv")); !os.IsNotExist(err) {
		t.Fatal("original file should be moved out of the import folder")
	}
	if _, err := os.Stat(filepath.Join(importDir, "completed", "report.csv")); err != nil {
		t.Fatalf("expected completed file: %v", err)
	}
}

func TestImporterSkipsUnsupported(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	os.WriteFile(filepath.Join(importDir, "notes.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(importDir, "~$lock.csv"), []byte("x"), 0o644)

	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, importDir)
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	// files left in place
	if _, err := os.Stat(filepath.Join(importDir, "notes.txt")); err != nil {
		t.Fatal("unsupported file should stay in place")
	}
	if _, err := os.Stat(filepath.Join(importDir, "~$lock.csv")); err != nil {
		t.Fatal("lock file should stay in place")
	}
}

func TestImporterLeavesFailedFilesInPlace(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	// broken CSV content? Actually a missing file can't exist — use a .csv with
	// an unreadable type instead: empty file -> empty conversion -> stays.
	os.WriteFile(filepath.Join(importDir, "bad.csv"), []byte(""), 0o644)

	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, importDir)
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(importDir, "bad.csv")); err != nil {
		t.Fatal("failed conversion should be left in the import folder")
	}
}

func TestImporterDuplicatesArchivedNotRetried(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	if _, err := lib.Create("report", "existing"); err != nil {
		t.Fatal(err)
	}
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	os.WriteFile(filepath.Join(importDir, "report.csv"), []byte("Name\nAlice\n"), 0o644)

	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, importDir)
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	// the duplicate is out of the scan path (completed/) and the file is
	// kept, not deleted
	if _, err := os.Stat(filepath.Join(importDir, "report.csv")); !os.IsNotExist(err) {
		t.Fatal("duplicate should be moved out of the import folder")
	}
	if _, err := os.Stat(filepath.Join(importDir, "completed", "duplicate-report.csv")); err != nil {
		t.Fatalf("duplicate should be archived in completed/: %v", err)
	}
	body, _ := lib.Read("report")
	if body != "existing" {
		t.Fatal("existing document should not be overwritten")
	}
	// a second scan is a clean no-op
	if err := j.Run(); err != nil {
		t.Fatalf("second scan should succeed: %v", err)
	}
}

func TestImporterUniqueCompletedNames(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	os.MkdirAll(filepath.Join(importDir, "completed"), 0o755)
	os.WriteFile(filepath.Join(importDir, "completed", "report.csv"), []byte("old\n"), 0o644)
	os.WriteFile(filepath.Join(importDir, "report.csv"), []byte("Name\nAlice\n"), 0o644)

	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, importDir)
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	// both files preserved
	if _, err := os.Stat(filepath.Join(importDir, "completed", "report-1.csv")); err != nil {
		t.Fatal("expected uniquely-named completed file")
	}
	if _, err := os.Stat(filepath.Join(importDir, "completed", "report.csv")); err != nil {
		t.Fatal("existing completed file should be untouched")
	}
}

func TestImporterMissingFolder(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	live := NewLive(map[string]time.Duration{"importer": time.Hour}, time.Hour, 14, 30, filepath.Join(root, "missing-folder"))
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}
	if err := j.Run(); err != nil {
		t.Fatalf("missing folder should be a no-op, got: %v", err)
	}
}

// An importer with interval 0 is disabled: Run is a no-op (RunAllNow at
// startup must not import), even when files are waiting.
func TestImporterDisabledAtZeroInterval(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "library"), 0o755)
	lib, _ := library.New(filepath.Join(root, "library"))
	importDir := filepath.Join(root, "import")
	os.MkdirAll(importDir, 0o755)
	os.WriteFile(filepath.Join(importDir, "report.csv"), []byte("Name,Role\nAlice,Engineer\n"), 0o644)

	live := NewLive(map[string]time.Duration{"importer": 0}, time.Hour, 14, 30, importDir)
	j := &Importer{Library: lib, Live: live, Logger: logging.New(t.TempDir(), "system", logging.LevelInfo), TagsPolicy: "open"}

	if err := j.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(importDir, "report.csv")); err != nil {
		t.Fatalf("disabled importer must not touch files: %v", err)
	}
	if ids, _ := lib.List(); len(ids) != 0 {
		t.Fatalf("disabled importer created documents: %v", ids)
	}
}
