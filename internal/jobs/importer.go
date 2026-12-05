package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/docimport"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/logging"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

// Importer scans the import folder for new files, converts them to Markdown,
// adds the result as a new document in the library, and moves the original
// file into the completed/ subdirectory. Skipped files (lock files,
// unsupported formats) are left alone; failed conversions stay in the import
// folder so they can be inspected.
type Importer struct {
	Library *library.Library
	Live    *Live
	Logger  *logging.Logger
	// PreApprovedTags / TagsPolicy are used when creating the imported
	// document's meta.json.
	PreApprovedTags []string
	TagsPolicy      string
}

func (j *Importer) Name() string            { return "importer" }
func (j *Importer) Interval() time.Duration { return j.Live.GetInterval("importer") }

// Run performs one scan. Never fatal: failures are logged and skipped.
func (j *Importer) Run() error {
	// A zero interval disables the job; RunAllNow at startup must not
	// fire a disabled importer.
	if j.Interval() <= 0 {
		return nil
	}
	folder := j.Live.ImportFolder()
	if folder == "" {
		return nil
	}
	if _, err := os.Stat(folder); err != nil {
		// No import folder yet — not an error; just skip the scan.
		return nil
	}

	entries, err := os.ReadDir(folder)
	if err != nil {
		return fmt.Errorf("read import folder: %w", err)
	}

	completedDir := filepath.Join(folder, "completed")
	processed := 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "~$") {
			continue // Office lock file — leave alone
		}
		if e.IsDir() {
			continue // skip subdirectories (incl. completed/)
		}
		srcPath := filepath.Join(folder, name)
		ext := strings.ToLower(filepath.Ext(name))
		conv := docimport.ConverterFor(ext)
		if conv == nil {
			j.log("skipping %s: unsupported format %q", name, ext)
			continue
		}
		if err := j.processFile(srcPath, name, conv, completedDir); err != nil {
			j.log("failed to import %s: %v", name, err)
			continue
		}
		processed++
	}
	if processed > 0 {
		j.log("imported %d file(s)", processed)
	}
	return nil
}

// processFile converts one file, creates the document, then moves the
// original into completed/. Any error leaves the file in place.
func (j *Importer) processFile(srcPath, name string, conv docimport.Converter, completedDir string) error {
	md, err := conv.Convert(srcPath)
	if err != nil {
		return fmt.Errorf("convert: %w", err)
	}
	if strings.TrimSpace(md) == "" {
		return fmt.Errorf("converted content is empty")
	}

	stem := strings.TrimSuffix(name, filepath.Ext(name))
	// The document ID is normalized by the library (lowercase, dashes).
	id, err := j.Library.Create(stem, md)
	if err != nil {
		// A document with this ID already exists (e.g. an earlier import
		// created it before the file was moved). That is terminal, not
		// transient: moving the file to completed/ keeps the scan clean
		// instead of retrying (and error-logging) it forever.
		if strings.Contains(err.Error(), "already exists") {
			if merr := j.duplicateFile(srcPath, name, completedDir, stem); merr != nil {
				return fmt.Errorf("create document: %w (also failed to archive duplicate: %v)", err, merr)
			}
			j.log("skipped %s: document %q already exists (file moved to completed/)", name, stem)
			return nil
		}
		return fmt.Errorf("create document: %w", err)
	}
	// Persist meta.json (title = file stem, no tags). Any failure after the
	// folder exists rolls it back — a meta-less document can never be listed
	// or trashed, which would wedge the importer on every subsequent scan.
	folder, err := library.ResolveExisting(j.Library.Root, id)
	if err != nil {
		j.Library.Delete(id)
		return fmt.Errorf("resolve document: %w", err)
	}
	meta := metadata.New(id, stem, "import")
	if err := meta.Validate(j.PreApprovedTags, j.TagsPolicy); err != nil {
		j.Library.Delete(id)
		return fmt.Errorf("validate meta: %w", err)
	}
	if err := meta.Save(folder); err != nil {
		j.Library.Delete(id)
		return fmt.Errorf("save meta: %w", err)
	}

	if err := os.MkdirAll(completedDir, 0o755); err != nil {
		return fmt.Errorf("create completed dir: %w", err)
	}
	destPath := uniqueDest(completedDir, name)
	if err := os.Rename(srcPath, destPath); err != nil {
		return fmt.Errorf("move file to completed: %w", err)
	}
	j.log("imported %s -> document %s", name, id)
	return nil
}

// duplicateFile archives a source file whose document already exists into
// completed/ under a non-conflicting name.
func (j *Importer) duplicateFile(srcPath, name, completedDir, stem string) error {
	if err := os.MkdirAll(completedDir, 0o755); err != nil {
		return err
	}
	dupName := "duplicate-" + name
	dest := uniqueDest(completedDir, dupName)
	return os.Rename(srcPath, dest)
}

// uniqueDest returns a non-conflicting destination path for name inside dir.
func uniqueDest(dir, name string) string {
	dest := filepath.Join(dir, name)
	if _, err := os.Stat(dest); err != nil {
		return dest
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	ext := filepath.Ext(name)
	for i := 1; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
		if _, err := os.Stat(candidate); err != nil {
			return candidate
		}
	}
}

func (j *Importer) log(format string, args ...any) {
	if j.Logger == nil {
		return
	}
	j.Logger.Info("importer: "+format, args...)
}
