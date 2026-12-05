// Package config loads and validates the Mark It Down configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AuthMode selects how roles are derived (spec §9).
type AuthMode string

const (
	// AuthModeIIS derives roles from IIS group claims per request.
	AuthModeIIS AuthMode = "iis"
	// AuthModeDev injects claims from devTestAccounts.
	AuthModeDev AuthMode = "dev"
)

// TagsPolicy selects the tag validation mode (spec §2.3).
type TagsPolicy string

const (
	TagsPolicyOpen        TagsPolicy = "open"
	TagsPolicyPreApproved TagsPolicy = "pre-approved"
)

// ValidationError reports a config problem with the field involved.
type ValidationError struct {
	Field string
	Err   error
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("config: %s: %s", e.Field, e.Err)
}

// DevAccount is a dev-mode test account (spec §7).
type DevAccount struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

// JobIntervals holds per-job intervals in seconds (spec §10).
type JobIntervals struct {
	Scanner        int `json:"scanner"`
	LockReaper     int `json:"lockReaper"`
	TempSweeper    int `json:"tempSweeper"`
	ImageCleanup   int `json:"imageCleanup"` // legacy key — kept for backwards compatibility (renamed to linkCleanup)
	LinkCleanup    int `json:"linkCleanup"`
	CacheRebuilder int `json:"cacheRebuilder"`
	LogPurging     int `json:"logPurging"`
	DeletedPurge   int `json:"deletedPurge"`
}

// Config is the validated, application-wide settings (spec §7).
type Config struct {
	// RootDir is the "application root" against which relative paths in the
	// config file are resolved. It is the parent of the `conf` directory
	// containing the config file (the convention used by deployments), or —
	// for non-standard layouts — the directory containing the config file.
	// It is not serialized to disk.
	RootDir string `json:"-"`

	LibraryFolder  string            `json:"libraryFolder"`
	CacheDB        string            `json:"cacheDb"`
	WebRoot        string            `json:"webRoot"`
	ListenAddr     string            `json:"listenAddr"`
	AuthMode       AuthMode          `json:"authMode"`
	ExpectedGroups map[string]string `json:"expectedGroups"`
	// IISAuth configures authMode "iis" (trusted reverse-proxy headers).
	IISAuth                   IISAuthConfig     `json:"iisAuth"`
	DevTestAccounts           []DevAccount      `json:"devTestAccounts"`
	LockTTLSeconds            int               `json:"lockTTLSeconds"`
	LockConfirmTimeoutSeconds int               `json:"lockConfirmTimeoutSeconds"`
	MaxVersionsPerDocument    int               `json:"maxVersionsPerDocument"`
	TempFileMaxAgeSeconds     int               `json:"tempFileMaxAgeSeconds"`
	Tags                      map[string]string `json:"tags"` // {"policy":"open"|"pre-approved"}
	PreApprovedTags           []string          `json:"preApprovedTags"`
	JobIntervals              JobIntervals      `json:"jobIntervalsSeconds"`
	LogLevel                  string            `json:"logLevel"`
	LogDirectory              string            `json:"logDirectory"`
	LogRetentionDays          int               `json:"logRetentionDays"`
	// DeletedDocumentsRetentionDays is how long a trashed document is kept in
	// __DELETED__ before the purging job removes it for good.
	DeletedDocumentsRetentionDays int      `json:"deletedDocumentsRetentionDays"`
	ImportFolder                  string   `json:"importFolder"`
	ImportScanIntervalSeconds     int      `json:"importScanIntervalSeconds"`
	RayomdPath                    string   `json:"rayomdPath"`
	TemplateDirectory             string   `json:"templateDirectory"`
	DefaultTemplate               string   `json:"defaultTemplate"`
	SystemTagsFile                string   `json:"systemTagsFile"`
	MandatoryTags                 []string `json:"mandatoryTags"`
	EnableHotReload               bool     `json:"enableHotReload"`
	// MaxSupplementaryBytes is the legacy key — kept for backwards
	// compatibility (renamed to maxSupplementaryMiB).
	MaxSupplementaryBytes int64 `json:"maxSupplementaryBytes"`
	// MaxSupplementaryMiB caps one supplementary upload, in MiB. 0 means
	// "unset" — defaults to 25 MiB.
	MaxSupplementaryMiB int `json:"maxSupplementaryMiB"`
	// JobDescriptions is an optional map of job name -> human-readable
	// description shown in the management page's Schedules & maintenance
	// section (stored in config.json; absent descriptions fall back to the
	// built-in defaults in the management page).
	JobDescriptions map[string]string `json:"jobDescriptions"`
}

// IISAuthConfig configures identity extraction for authMode "iis": the
// reverse proxy (IIS with Windows Authentication + ARR) injects trusted
// headers that this application maps to a Claim. SharedSecret proves the
// headers came from the configured proxy and not from a client.
type IISAuthConfig struct {
	// UserHeader carries the authenticated identity (e.g. DOMAIN\user).
	UserHeader string `json:"userHeader"`
	// GroupsHeader carries semicolon-separated group names/SIDs.
	GroupsHeader string `json:"groupsHeader"`
	// SharedSecret is the constant-time-compared value of the proxy token
	// header (X-Auth-Token). Required in iis mode.
	SharedSecret string `json:"sharedSecret"`
	// FallbackRole applies when no presented group maps to a role in
	// expectedGroups. Empty means deny (403).
	FallbackRole string `json:"fallbackRole"`
}

// TagsPolicy returns the effective tag policy (spec §2.3).
func (c *Config) TagsPolicy() TagsPolicy {
	if p, ok := c.Tags["policy"]; ok && p != "" {
		return TagsPolicy(p)
	}
	return TagsPolicyOpen
}

// Load reads the config file at path, validates it, and returns the parsed config.
// It fails fast with a *ValidationError (or wrapped error) on any problem.
// Relative paths inside the file are resolved against the application root
// (see RootDir) — never against the process working directory — so the
// binary runs correctly from any launch directory.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	// importScanIntervalSeconds is tri-state: absent keeps the 60s default,
	// explicit 0 disables the importer, positive sets the interval. Detect
	// presence with a shadow decode so an explicit 0 is respected (the
	// management page uses 0 to disable the job).
	var raw struct {
		ImportScanIntervalSeconds *int `json:"importScanIntervalSeconds"`
	}
	if err := json.Unmarshal(data, &raw); err == nil && raw.ImportScanIntervalSeconds == nil && c.ImportScanIntervalSeconds == 0 {
		c.ImportScanIntervalSeconds = 60
	}
	// Backwards compatibility: the "imageCleanup" interval was renamed to
	// "linkCleanup". A file carrying only the legacy key keeps working.
	if c.JobIntervals.LinkCleanup == 0 && c.JobIntervals.ImageCleanup > 0 {
		c.JobIntervals.LinkCleanup = c.JobIntervals.ImageCleanup
	}
	c.JobIntervals.ImageCleanup = 0
	// Backwards compatibility: the supplementary cap was renamed from bytes
	// to MiB. A file carrying only the legacy key keeps working (rounded up
	// so the cap is never tightened below its configured value).
	if c.MaxSupplementaryMiB == 0 && c.MaxSupplementaryBytes > 0 {
		c.MaxSupplementaryMiB = int((c.MaxSupplementaryBytes + 1024*1024 - 1) / (1024 * 1024))
	}
	c.MaxSupplementaryBytes = 0
	c.RootDir = rootDir(path)
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// rootDir derives the application root from the config file path: the parent
// of the `conf` directory when the config lives in a `conf` subdirectory,
// otherwise the directory containing the config file.
func rootDir(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	dir := filepath.Dir(abs)
	if filepath.Base(dir) == "conf" {
		return filepath.Dir(dir)
	}
	return dir
}

// Resolve returns the absolute form of path: an absolute path is returned
// unchanged; a relative one is resolved against the application root
// (config directory's parent when the config lives in conf/).
func (c *Config) Resolve(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if c.RootDir == "" {
		return path
	}
	return filepath.Join(c.RootDir, path)
}

// applyDefaults fills in missing values with their defaults (spec §7).
func (c *Config) applyDefaults() {
	// iis identity header names (documented in docs/iis-proxy.md).
	if strings.TrimSpace(c.IISAuth.UserHeader) == "" {
		c.IISAuth.UserHeader = "X-Auth-User"
	}
	if strings.TrimSpace(c.IISAuth.GroupsHeader) == "" {
		c.IISAuth.GroupsHeader = "X-Auth-Groups"
	}
	if strings.TrimSpace(c.LogDirectory) == "" {
		c.LogDirectory = "logs"
	}
	if c.LogRetentionDays <= 0 {
		c.LogRetentionDays = 14
	}
	if strings.TrimSpace(c.ImportFolder) == "" {
		c.ImportFolder = "import"
	}
	if strings.TrimSpace(c.RayomdPath) == "" {
		c.RayomdPath = "utilities/rayomd"
	}
	if strings.TrimSpace(c.SystemTagsFile) == "" {
		c.SystemTagsFile = "tags.txt"
	}
	if strings.TrimSpace(c.TemplateDirectory) == "" {
		c.TemplateDirectory = "templates"
	}
	if c.MaxSupplementaryMiB <= 0 {
		c.MaxSupplementaryMiB = 25
	}
	if c.DeletedDocumentsRetentionDays <= 0 {
		c.DeletedDocumentsRetentionDays = 30
	}
	if c.JobIntervals.DeletedPurge <= 0 {
		c.JobIntervals.DeletedPurge = 86400
	}
	if c.JobIntervals.LogPurging <= 0 {
		c.JobIntervals.LogPurging = 86400
	}
	if strings.TrimSpace(c.LogLevel) == "" {
		c.LogLevel = "info"
	}
}

// hasPathEscape reports whether a relative path escapes its base via a
// ".." path component. Substring matches like "my..folder" are fine — only
// whole components count.
func hasPathEscape(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// relPathOK reports whether a relative config path is acceptable: no ".."
// components. Absolute paths are admin-controlled and allowed.
func relPathOK(path string) bool {
	return filepath.IsAbs(path) || !hasPathEscape(path)
}

// validate checks all required fields and cross-field invariants (spec §7).
func (c *Config) validate() error {
	if c.LibraryFolder == "" {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.LibraryFolder) {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	libAbs := c.Resolve(c.LibraryFolder)
	// Must exist and be a directory.
	fi, err := os.Stat(libAbs)
	if err != nil {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not accessible: %w", err)}
	}
	if !fi.IsDir() {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not a directory")}
	}
	// Must exist and be writable (best-effort probe: create+delete a temp file).
	tmp, err := os.CreateTemp(libAbs, ".config-probe-*")
	if err != nil {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not writable: %w", err)}
	}
	tmp.Close()
	os.Remove(tmp.Name())

	// cacheDb is deprecated and ignored (the cache subsystem is unwired until
	// a future performance phase); the key is accepted for backward
	// compatibility but no longer validated or used.

	if c.WebRoot == "" {
		return &ValidationError{Field: "webRoot", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.WebRoot) {
		return &ValidationError{Field: "webRoot", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	webAbs := c.Resolve(c.WebRoot)
	if fi, err := os.Stat(webAbs); err != nil || !fi.IsDir() {
		return &ValidationError{Field: "webRoot", Err: fmt.Errorf("directory not found: %s", c.WebRoot)}
	}

	if c.ListenAddr == "" {
		return &ValidationError{Field: "listenAddr", Err: fmt.Errorf("required")}
	}

	switch c.AuthMode {
	case AuthModeIIS:
		if len(c.ExpectedGroups) == 0 {
			return &ValidationError{Field: "expectedGroups", Err: fmt.Errorf("required in iis mode (group → role mapping)")}
		}
		for g, role := range c.ExpectedGroups {
			if strings.TrimSpace(g) == "" {
				return &ValidationError{Field: "expectedGroups", Err: fmt.Errorf("group names must not be empty")}
			}
			switch role {
			case "viewer", "editor", "admin":
			default:
				return &ValidationError{Field: fmt.Sprintf("expectedGroups[%q]", g), Err: fmt.Errorf("must be viewer|editor|admin")}
			}
		}
		if strings.TrimSpace(c.IISAuth.SharedSecret) == "" {
			return &ValidationError{Field: "iisAuth.sharedSecret", Err: fmt.Errorf("required in iis mode (proxy trust token)")}
		}
		if len(c.IISAuth.SharedSecret) < 16 {
			return &ValidationError{Field: "iisAuth.sharedSecret", Err: fmt.Errorf("must be at least 16 characters")}
		}
		switch c.IISAuth.FallbackRole {
		case "", "viewer", "editor", "admin":
		default:
			return &ValidationError{Field: "iisAuth.fallbackRole", Err: fmt.Errorf("must be empty, viewer, editor or admin")}
		}
	case AuthModeDev:
		if len(c.DevTestAccounts) == 0 {
			return &ValidationError{Field: "devTestAccounts", Err: fmt.Errorf("required in dev mode")}
		}
		for i, a := range c.DevTestAccounts {
			if a.Username == "" {
				return &ValidationError{Field: fmt.Sprintf("devTestAccounts[%d].username", i), Err: fmt.Errorf("required")}
			}
			switch a.Role {
			case "viewer", "editor", "admin":
			default:
				return &ValidationError{Field: fmt.Sprintf("devTestAccounts[%d].role", i), Err: fmt.Errorf("must be viewer|editor|admin")}
			}
		}
	default:
		return &ValidationError{Field: "authMode", Err: fmt.Errorf("must be \"iis\" or \"dev\"")}
	}

	if c.LockTTLSeconds <= 0 {
		return &ValidationError{Field: "lockTTLSeconds", Err: fmt.Errorf("must be > 0")}
	}
	if c.LockConfirmTimeoutSeconds <= 0 {
		return &ValidationError{Field: "lockConfirmTimeoutSeconds", Err: fmt.Errorf("must be > 0")}
	}
	if c.MaxVersionsPerDocument < 1 {
		return &ValidationError{Field: "maxVersionsPerDocument", Err: fmt.Errorf("must be >= 1")}
	}
	if c.TempFileMaxAgeSeconds <= 0 {
		return &ValidationError{Field: "tempFileMaxAgeSeconds", Err: fmt.Errorf("must be > 0")}
	}

	switch c.TagsPolicy() {
	case TagsPolicyOpen, TagsPolicyPreApproved:
	default:
		return &ValidationError{Field: "tags.policy", Err: fmt.Errorf("must be \"open\" or \"pre-approved\"")}
	}
	if c.TagsPolicy() == TagsPolicyPreApproved && len(c.PreApprovedTags) == 0 {
		return &ValidationError{Field: "preApprovedTags", Err: fmt.Errorf("required when tags.policy is \"pre-approved\"")}
	}

	if c.JobIntervals.Scanner < 0 || c.JobIntervals.LockReaper < 0 ||
		c.JobIntervals.TempSweeper < 0 || c.JobIntervals.LinkCleanup < 0 ||
		c.JobIntervals.LogPurging < 0 || c.JobIntervals.DeletedPurge < 0 {
		return &ValidationError{Field: "jobIntervalsSeconds", Err: fmt.Errorf("values must be >= 0")}
	}
	if c.DeletedDocumentsRetentionDays < 1 {
		return &ValidationError{Field: "deletedDocumentsRetentionDays", Err: fmt.Errorf("must be >= 1")}
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return &ValidationError{Field: "logLevel", Err: fmt.Errorf("must be debug|info|warn|error")}
	}

	// Log/import folders: either relative (resolved against the working
	// directory) or absolute. Reject traversal-ish relative paths that are
	// empty or would escape the application root.
	if strings.TrimSpace(c.LogDirectory) == "" {
		return &ValidationError{Field: "logDirectory", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.LogDirectory) {
		return &ValidationError{Field: "logDirectory", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	if strings.TrimSpace(c.ImportFolder) == "" {
		return &ValidationError{Field: "importFolder", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.ImportFolder) {
		return &ValidationError{Field: "importFolder", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	if c.LogRetentionDays < 1 {
		return &ValidationError{Field: "logRetentionDays", Err: fmt.Errorf("must be >= 1")}
	}
	if c.ImportScanIntervalSeconds < 0 {
		return &ValidationError{Field: "importScanIntervalSeconds", Err: fmt.Errorf("must be >= 0")}
	}
	if strings.TrimSpace(c.RayomdPath) == "" {
		return &ValidationError{Field: "rayomdPath", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.RayomdPath) {
		return &ValidationError{Field: "rayomdPath", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	if strings.TrimSpace(c.TemplateDirectory) == "" {
		return &ValidationError{Field: "templateDirectory", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.TemplateDirectory) {
		return &ValidationError{Field: "templateDirectory", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	if strings.TrimSpace(c.SystemTagsFile) == "" {
		return &ValidationError{Field: "systemTagsFile", Err: fmt.Errorf("required")}
	}
	if !relPathOK(c.SystemTagsFile) {
		return &ValidationError{Field: "systemTagsFile", Err: fmt.Errorf("must not contain '..' (relative path)")}
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(c.SystemTagsFile)), ".txt") {
		return &ValidationError{Field: "systemTagsFile", Err: fmt.Errorf("must be a .txt file name")}
	}
	if c.MaxSupplementaryMiB < 1 {
		return &ValidationError{Field: "maxSupplementaryMiB", Err: fmt.Errorf("must be >= 1 MiB")}
	}
	if c.MaxSupplementaryMiB > 100 {
		return &ValidationError{Field: "maxSupplementaryMiB", Err: fmt.Errorf("must be <= 100 MiB")}
	}
	for i, t := range c.MandatoryTags {
		tag := strings.ToLower(strings.TrimSpace(t))
		if tag == "" {
			return &ValidationError{Field: fmt.Sprintf("mandatoryTags[%d]", i), Err: fmt.Errorf("must not be empty")}
		}
		if strings.ContainsAny(tag, `/\:*?"<>|`) {
			return &ValidationError{Field: fmt.Sprintf("mandatoryTags[%d]", i), Err: fmt.Errorf("contains invalid characters")}
		}
	}
	if strings.TrimSpace(c.DefaultTemplate) != "" {
		if strings.ContainsAny(c.DefaultTemplate, `/\`) || strings.Contains(c.DefaultTemplate, "..") {
			return &ValidationError{Field: "defaultTemplate", Err: fmt.Errorf("must be a plain .md file name")}
		}
		if !strings.HasSuffix(strings.ToLower(c.DefaultTemplate), ".md") {
			return &ValidationError{Field: "defaultTemplate", Err: fmt.Errorf("must be a .md file name")}
		}
	}

	return nil
}
