package config

import (
	"os"
	"path/filepath"
	"encoding/json"
	"testing"
)

// writeValid writes a minimal valid config into a temp dir and returns its path.
// Library folder and webRoot point at temp dirs.
func writeValid(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	lib := filepath.Join(dir, "library")
	web := filepath.Join(dir, "web")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{
  "libraryFolder": "` + lib + `",
  "cacheDb": "` + filepath.Join(dir, "cache.db") + `",
  "webRoot": "` + web + `",
  "listenAddr": "127.0.0.1:8080",
  "authMode": "dev",
  "devTestAccounts": [
    { "username": "alice", "role": "editor" },
    { "username": "bob", "role": "viewer" },
    { "username": "cara", "role": "admin" }
  ],
  "lockTTLSeconds": 1800,
  "lockConfirmTimeoutSeconds": 300,
  "maxVersionsPerDocument": 20,
  "tempFileMaxAgeSeconds": 86400,
  "tags": { "policy": "open" },
  "jobIntervalsSeconds": { "scanner": 300, "lockReaper": 60, "tempSweeper": 600, "imageCleanup": 3600, "reconciler": 300, "cacheRebuilder": 0 },
  "logLevel": "info"
}`
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, lib
}

func TestLoadValid(t *testing.T) {
	path, _ := writeValid(t)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if c.LibraryFolder == "" || c.WebRoot == "" {
		t.Fatalf("expected populated folders, got %+v", c)
	}
	if c.AuthMode != AuthModeDev {
		t.Fatalf("expected dev auth mode, got %q", c.AuthMode)
	}
	if c.TagsPolicy() != TagsPolicyOpen {
		t.Fatalf("expected open tag policy, got %q", c.TagsPolicy())
	}
}

func TestMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestBadJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	os.WriteFile(path, []byte("{not json"), 0o644)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

// mutateValid loads the valid config, applies a function to the JSON source
// (simpler: rewrite fields in the file), then loads again and expects an error.
func mutateValid(t *testing.T, fn func(map[string]any)) {
	t.Helper()
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	fn(m)
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
}

func TestMissingLibraryFolder(t *testing.T) {
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	_ = data
	// rewrite with a missing libraryFolder
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	m["libraryFolder"] = filepath.Join(t.TempDir(), "does-not-exist")
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for missing libraryFolder")
	}
	var ve *ValidationError
	if !isValidationError(err, &ve) || ve.Field != "libraryFolder" {
		t.Fatalf("expected libraryFolder ValidationError, got %v", err)
	}
}

func TestBadAuthMode(t *testing.T) {
	mutateValid(t, func(m map[string]any) { m["authMode"] = "oauth" })
}

func TestBadRole(t *testing.T) {
	mutateValid(t, func(m map[string]any) {
		m["devTestAccounts"] = []map[string]any{{"username": "x", "role": "root"}}
	})
}

func TestPreApprovedWithoutTags(t *testing.T) {
	mutateValid(t, func(m map[string]any) {
		m["tags"] = map[string]any{"policy": "pre-approved"}
		m["preApprovedTags"] = []string{}
	})
}

func TestIisModeMissingGroups(t *testing.T) {
	mutateValid(t, func(m map[string]any) {
		m["authMode"] = "iis"
		m["expectedGroups"] = map[string]any{}
		delete(m, "devTestAccounts")
	})
}

func TestNegativeIntervals(t *testing.T) {
	mutateValid(t, func(m map[string]any) {
		m["jobIntervalsSeconds"] = map[string]any{"scanner": -1}
	})
}

func TestBadLogLevel(t *testing.T) {
	mutateValid(t, func(m map[string]any) { m["logLevel"] = "verbose" })
}

func TestMaxVersionsZero(t *testing.T) {
	mutateValid(t, func(m map[string]any) { m["maxVersionsPerDocument"] = 0 })
}

func TestBadWebRoot(t *testing.T) {
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	m["webRoot"] = filepath.Join(t.TempDir(), "nope")
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for bad webRoot")
	}
}

func jsonUnmarshal(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func isValidationError(err error, out **ValidationError) bool {
	if err == nil {
		return false
	}
	for {
		if ve, ok := err.(*ValidationError); ok {
			*out = ve
			return true
		}
		u := unwrap(err)
		if u == nil {
			return false
		}
		err = u
	}
}

func unwrap(err error) error {
	type unwrapper interface{ Unwrap() error }
	u, ok := err.(unwrapper)
	if !ok {
		return nil
	}
	return u.Unwrap()
}
