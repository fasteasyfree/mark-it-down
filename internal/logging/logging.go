// Package logging provides daily, timestamped file loggers for the
// system schedules/maintenance and the user actions (spec §management).
//
// Two categories exist:
//   - "system":  system schedules and maintenance (jobs, maintenance purge)
//   - "actions": user actions (API operations that change state)
//
// Each category writes to its own file per day:
//
//	<logDirectory>/<category>-2006-01-02.log
//
// Lines carry a full RFC3339 timestamp so a file can be searched and
// ordered trivially. The active level is driven by config `logLevel`
// (debug|info|warn|error). Files older than `logRetentionDays` are
// purged by the maintenance job.
package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Level is a severity level.
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	}
	return "unknown"
}

// ParseLevel converts a config string ("debug"|"info"|"warn"|"error") to a Level.
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug", "":
		return LevelDebug, nil
	case "info":
		return LevelInfo, nil
	case "warn", "warning":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	}
	return LevelInfo, fmt.Errorf("unknown log level %q (want debug|info|warn|error)", s)
}

// Logger writes timestamped lines to one category's daily file.
type Logger struct {
	mu       sync.Mutex
	dir      string
	category string
	level    Level
	write    func(path string, line []byte) error // test hook
}

// New builds a Logger writing to dir for the given category.
func New(dir, category string, level Level) *Logger {
	if category == "" {
		category = "system"
	}
	return &Logger{dir: dir, category: category, level: level}
}

// Dir returns the log directory the logger writes to.
func (l *Logger) Dir() string { return l.dir }

// Category returns the log category ("system"|"actions").
func (l *Logger) Category() string { return l.category }

// Level returns the current active level.
func (l *Logger) Level() Level {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.level
}

// SetLevel updates the active level (used when config changes are applied).
func (l *Logger) SetLevel(level Level) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level = level
}

// Filename returns the filename for a date, e.g. "actions-2026-12-02.log".
func (l *Logger) Filename(t time.Time) string {
	return fmt.Sprintf("%s-%s.log", l.category, t.Format("2006-01-02"))
}

func (l *Logger) path(t time.Time) string {
	return filepath.Join(l.dir, l.Filename(t))
}

// Log writes one line at the given level. Failures are silently ignored by
// the caller's `...` — logging must never crash the application.
func (l *Logger) Log(level Level, format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if level < l.level {
		return
	}
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().UTC().Format(time.RFC3339), level.String(), fmt.Sprintf(format, args...))
	if l.write != nil {
		_ = l.write(l.path(time.Now()), []byte(line))
		return
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(l.path(time.Now()), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write([]byte(line))
}

// Info logs at info level.
func (l *Logger) Info(format string, args ...any) { l.Log(LevelInfo, format, args...) }

// Warn logs at warn level.
func (l *Logger) Warn(format string, args ...any) { l.Log(LevelWarn, format, args...) }

// Error logs at error level.
func (l *Logger) Error(format string, args ...any) { l.Log(LevelError, format, args...) }

// Debug logs at debug level.
func (l *Logger) Debug(format string, args ...any) { l.Log(LevelDebug, format, args...) }

// PurgeOlderThan deletes this category's log files whose date is older than
// retentionDays relative to today. Returns the number of files removed.
func (l *Logger) PurgeOlderThan(retentionDays int, now time.Time) (int, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -retentionDays)
	prefix := l.category + "-"
	suffix := ".log"
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
		t, err := time.Parse("2006-01-02", datePart)
		if err != nil {
			continue
		}
		if t.After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(l.dir, name)); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// SetWriteHook (test-only) lets a test capture lines instead of writing files.
func (l *Logger) SetWriteHook(f func(path string, line []byte) error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write = f
}
