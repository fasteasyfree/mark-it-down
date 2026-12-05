package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
  "jobIntervalsSeconds": { "scanner": 300, "lockReaper": 60, "tempSweeper": 600, "linkCleanup": 3600, "reconciler": 300, "cacheRebuilder": 0 },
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

// authMode "iis" is implemented (round 3, development13 P2): it requires a
// group→role mapping and a proxy shared secret, and validates the rest.
func TestIisModeValidation(t *testing.T) {
	load := func(mutate func(map[string]any)) (*Config, error) {
		path, _ := writeValid(t)
		data, _ := os.ReadFile(path)
		var m map[string]any
		jsonUnmarshal(t, data, &m)
		m["authMode"] = "iis"
		delete(m, "devTestAccounts")
		mutate(m)
		out, _ := jsonMarshal(m)
		p := t.TempDir() + "/iis.json"
		os.WriteFile(p, out, 0o644)
		return Load(p)
	}
	// missing expectedGroups + secret → rejected
	if _, err := load(func(m map[string]any) {}); err == nil {
		t.Fatal("expected error for bare iis config")
	}
	// missing secret → rejected
	if _, err := load(func(m map[string]any) {
		m["expectedGroups"] = map[string]any{"G1": "editor"}
	}); err == nil {
		t.Fatal("expected error without sharedSecret")
	}
	// short secret → rejected
	if _, err := load(func(m map[string]any) {
		m["expectedGroups"] = map[string]any{"G1": "editor"}
		m["iisAuth"] = map[string]any{"sharedSecret": "short"}
	}); err == nil {
		t.Fatal("expected error for short secret")
	}
	// bad role value → rejected
	if _, err := load(func(m map[string]any) {
		m["expectedGroups"] = map[string]any{"G1": "root"}
		m["iisAuth"] = map[string]any{"sharedSecret": "0123456789abcdef"}
	}); err == nil {
		t.Fatal("expected error for bad group role")
	}
	// valid config → loads, header defaults applied
	c, err := load(func(m map[string]any) {
		m["expectedGroups"] = map[string]any{"MARKITDOWN\\Editors": "editor"}
		m["iisAuth"] = map[string]any{"sharedSecret": "0123456789abcdef"}
	})
	if err != nil {
		t.Fatalf("valid iis config rejected: %v", err)
	}
	if c.IISAuth.UserHeader != "X-Auth-User" || c.IISAuth.GroupsHeader != "X-Auth-Groups" {
		t.Fatalf("header defaults not applied: %+v", c.IISAuth)
	}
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

func TestNewDefaultsApplied(t *testing.T) {
	path, _ := writeValid(t)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if c.LogDirectory != "logs" {
		t.Fatalf("LogDirectory = %q, want logs", c.LogDirectory)
	}
	if c.LogRetentionDays != 14 {
		t.Fatalf("LogRetentionDays = %d, want 14", c.LogRetentionDays)
	}
	if c.ImportFolder != "import" {
		t.Fatalf("ImportFolder = %q, want import", c.ImportFolder)
	}
	if c.ImportScanIntervalSeconds != 60 {
		t.Fatalf("ImportScanIntervalSeconds = %d, want 60", c.ImportScanIntervalSeconds)
	}
	if c.JobIntervals.LogPurging != 86400 {
		t.Fatalf("JobIntervals.LogPurging = %d, want 86400", c.JobIntervals.LogPurging)
	}
}

func TestExplicitValuesPreserved(t *testing.T) {
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	m["logDirectory"] = "mylogs"
	m["logRetentionDays"] = 30
	m["importFolder"] = "inbox"
	m["importScanIntervalSeconds"] = 120
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.LogDirectory != "mylogs" {
		t.Fatalf("LogDirectory = %q", c.LogDirectory)
	}
	if c.LogRetentionDays != 30 {
		t.Fatalf("LogRetentionDays = %d", c.LogRetentionDays)
	}
	if c.ImportFolder != "inbox" {
		t.Fatalf("ImportFolder = %q", c.ImportFolder)
	}
	if c.ImportScanIntervalSeconds != 120 {
		t.Fatalf("ImportScanIntervalSeconds = %d", c.ImportScanIntervalSeconds)
	}
}

func TestLogDirectoryTraversalRejected(t *testing.T) {
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	m["logDirectory"] = "../escape"
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for logDirectory with '..'")
	}
}

func TestImportFolderTraversalRejected(t *testing.T) {
	path, _ := writeValid(t)
	data, _ := os.ReadFile(path)
	var m map[string]any
	jsonUnmarshal(t, data, &m)
	m["importFolder"] = "../outside"
	out, _ := jsonMarshal(m)
	os.WriteFile(path, out, 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for importFolder with ..")
	}
}

func TestRelativePathsResolveAgainstApplicationRoot(t *testing.T) {
	// Layout mirroring the deployment: <root>/conf/config.json with
	// relative paths that must resolve under <root>.
	dir := t.TempDir()
	appRoot := dir
	confDir := filepath.Join(appRoot, "conf")
	lib := filepath.Join(appRoot, "library")
	web := filepath.Join(appRoot, "web")
	for _, d := range []string{confDir, lib, web} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := `{
  "libraryFolder": "library",
  "cacheDb": "data/cache.db",
  "webRoot": "web",
  "listenAddr": "127.0.0.1:8080",
  "authMode": "dev",
  "devTestAccounts": [ { "username": "alice", "role": "editor" } ],
  "lockTTLSeconds": 1800,
  "lockConfirmTimeoutSeconds": 300,
  "maxVersionsPerDocument": 20,
  "tempFileMaxAgeSeconds": 86400,
  "tags": { "policy": "open" },
  "jobIntervalsSeconds": { "scanner": 300, "lockReaper": 60, "tempSweeper": 600, "linkCleanup": 3600, "reconciler": 300, "cacheRebuilder": 0 },
  "logLevel": "info",
  "logRetentionDays": 14,
  "importFolder": "import",
  "importScanIntervalSeconds": 60
}`
	path := filepath.Join(confDir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	// Change the working directory to prove the root is derived from the
	// config file, not the process cwd.
	rel, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(rel) })

	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if c.RootDir != appRoot {
		t.Fatalf("RootDir = %s, want %s", c.RootDir, appRoot)
	}
	if got := c.Resolve(c.LibraryFolder); got != lib {
		t.Fatalf("Resolve(libraryFolder) = %s, want %s", got, lib)
	}
	if got := c.Resolve(c.WebRoot); got != web {
		t.Fatalf("Resolve(webRoot) = %s, want %s", got, web)
	}
	if got := c.Resolve(c.ImportFolder); got != filepath.Join(appRoot, "import") {
		t.Fatalf("Resolve(importFolder) = %s", got)
	}
	// absolute paths pass through unchanged
	if got := c.Resolve("/abs/path"); got != "/abs/path" {
		t.Fatalf("absolute path mutated: %s", got)
	}
}

func TestRootDirFallbackForNonConfLayout(t *testing.T) {
	// Non-standard layout: config directly in the app root (no conf/ dir).
	dir := t.TempDir()
	lib := filepath.Join(dir, "library")
	web := filepath.Join(dir, "web")
	for _, d := range []string{lib, web} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := `{
  "libraryFolder": "library",
  "cacheDb": "data/cache.db",
  "webRoot": "web",
  "listenAddr": "127.0.0.1:8080",
  "authMode": "dev",
  "devTestAccounts": [ { "username": "alice", "role": "editor" } ],
  "lockTTLSeconds": 1800,
  "lockConfirmTimeoutSeconds": 300,
  "maxVersionsPerDocument": 20,
  "tempFileMaxAgeSeconds": 86400,
  "tags": { "policy": "open" },
  "jobIntervalsSeconds": { "scanner": 300, "lockReaper": 60, "tempSweeper": 600, "linkCleanup": 3600, "reconciler": 300, "cacheRebuilder": 0 },
  "logLevel": "info"
}`
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if c.RootDir != dir {
		t.Fatalf("RootDir = %s, want %s", c.RootDir, dir)
	}
	if got := c.Resolve(c.LibraryFolder); got != lib {
		t.Fatalf("Resolve(libraryFolder) = %s, want %s", got, lib)
	}
}

func TestLegacyImageCleanupKeyMigrated(t *testing.T) {
	// An old config.json carrying the pre-rename "imageCleanup" interval keeps
	// working after the rename to "linkCleanup".
	path, _ := writeValid(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	ji := raw["jobIntervalsSeconds"].(map[string]any)
	delete(ji, "linkCleanup")
	ji["imageCleanup"] = 3600
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.JobIntervals.LinkCleanup != 3600 {
		t.Fatalf("LinkCleanup = %d, want 3600 (migrated from imageCleanup)", cfg.JobIntervals.LinkCleanup)
	}
	if cfg.JobIntervals.ImageCleanup != 0 {
		t.Fatalf("legacy ImageCleanup field should be zeroed, got %d", cfg.JobIntervals.ImageCleanup)
	}
}

func TestExplicitLinkCleanupWinsOverLegacy(t *testing.T) {
	path, _ := writeValid(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	ji := raw["jobIntervalsSeconds"].(map[string]any)
	ji["imageCleanup"] = 9999
	ji["linkCleanup"] = 120
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.JobIntervals.LinkCleanup != 120 {
		t.Fatalf("LinkCleanup = %d, want 120 (explicit key wins)", cfg.JobIntervals.LinkCleanup)
	}
}

func TestLegacyMaxSupplementaryBytesMigratedToMiB(t *testing.T) {
	// An old config.json carrying the byte cap keeps working after the rename
	// to MiB (rounded up so the cap is never tightened).
	path, _ := writeValid(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "maxSupplementaryMiB")
	raw["maxSupplementaryBytes"] = 26214400 // 25 MiB exactly
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSupplementaryMiB != 25 {
		t.Fatalf("MaxSupplementaryMiB = %d, want 25 (migrated from 26214400 bytes)", cfg.MaxSupplementaryMiB)
	}
	if cfg.MaxSupplementaryBytes != 0 {
		t.Fatalf("legacy MaxSupplementaryBytes field should be zeroed, got %d", cfg.MaxSupplementaryBytes)
	}
}

func TestLegacyMaxSupplementaryBytesRoundsUp(t *testing.T) {
	path, _ := writeValid(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "maxSupplementaryMiB")
	raw["maxSupplementaryBytes"] = 1024*1024 + 1 // 1 MiB + 1 byte
	data, _ = json.Marshal(raw)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSupplementaryMiB != 2 {
		t.Fatalf("MaxSupplementaryMiB = %d, want 2 (rounded up)", cfg.MaxSupplementaryMiB)
	}
}

// Relative path fields must reject ".." components but allow names that
// merely contain dots (e.g. "my..folder").
func TestRelativePathEscapeComponents(t *testing.T) {
	path, _ := writeValid(t)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// "my..folder" is a legitimate component, not an escape.
	dotted := filepath.Join(t.TempDir(), "my..folder")
	os.MkdirAll(dotted, 0o755)
	c.LibraryFolder = dotted
	if err := c.validate(); err != nil {
		t.Fatalf("dotted component rejected: %v", err)
	}
	// A real escape component is rejected even when the folder exists
	// after resolution.
	c.LibraryFolder = "../" + filepath.Base(t.TempDir())
	err = c.validate()
	if err == nil {
		t.Fatal("expected '..' component rejection")
	}
	ve, ok := err.(*ValidationError)
	if !ok || ve.Field != "libraryFolder" {
		t.Fatalf("unexpected error: %v", err)
	}
	c.LibraryFolder = "sub/../.."
	if err := c.validate(); err == nil {
		t.Fatal("expected '..' component rejection")
	}
}

// importScanIntervalSeconds is tri-state: absent → 60 default, explicit 0 →
// importer disabled, positive → as given.
func TestImportScanIntervalTriState(t *testing.T) {
	path, _ := writeValid(t)
	// absent → 60
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.ImportScanIntervalSeconds != 60 {
		t.Fatalf("absent = %d, want 60", c.ImportScanIntervalSeconds)
	}
	// explicit 0 stays 0
	raw, _ := os.ReadFile(path)
	p0 := t.TempDir() + "/zero.json"
	os.WriteFile(p0, []byte(strings.Replace(string(raw), `"listenAddr"`, `"importScanIntervalSeconds": 0, "listenAddr"`, 1)), 0o644)
	c, err = Load(p0)
	if err != nil {
		t.Fatal(err)
	}
	if c.ImportScanIntervalSeconds != 0 {
		t.Fatalf("explicit 0 = %d, want 0", c.ImportScanIntervalSeconds)
	}
}

// Old config files carrying the removed "reconciler" interval key still
// load (the key is silently ignored, like cacheRebuilder).
func TestLegacyReconcilerKeyTolerated(t *testing.T) {
	path, _ := writeValid(t)
	raw, _ := os.ReadFile(path)
	p := t.TempDir() + "/legacy.json"
	os.WriteFile(p, []byte(strings.Replace(string(raw), `"listenAddr"`, `"reconciler": 300, "listenAddr"`, 1)), 0o644)
	if _, err := Load(p); err != nil {
		t.Fatalf("legacy reconciler key rejected: %v", err)
	}
}

// The shipped example config must stay loadable (guards against drift as
// keys are added/removed).
func TestExampleConfigLoads(t *testing.T) {
	path := filepath.Join("..", "..", "conf", "config.example.json")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("example config not found: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("example config is not valid JSON: %v", err)
	}
	dir := t.TempDir()
	lib := filepath.Join(dir, "library")
	web := filepath.Join(dir, "web")
	os.MkdirAll(lib, 0o755)
	os.MkdirAll(web, 0o755)
	m["libraryFolder"] = lib
	m["webRoot"] = web
	m["listenAddr"] = "127.0.0.1:0"
	out, _ := jsonMarshal(m)
	p := filepath.Join(dir, "config.json")
	os.WriteFile(p, out, 0o644)
	if _, err := Load(p); err != nil {
		t.Fatalf("example config failed to load: %v", err)
	}
}
