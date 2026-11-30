// Package config loads and validates the Mark It Down configuration file.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	TagsPolicyOpen          TagsPolicy = "open"
	TagsPolicyPreApproved   TagsPolicy = "pre-approved"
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
	Scanner         int `json:"scanner"`
	LockReaper      int `json:"lockReaper"`
	TempSweeper     int `json:"tempSweeper"`
	ImageCleanup    int `json:"imageCleanup"`
	Reconciler      int `json:"reconciler"`
	CacheRebuilder  int `json:"cacheRebuilder"`
}

// Config is the validated, application-wide settings (spec §7).
type Config struct {
	LibraryFolder        string                  `json:"libraryFolder"`
	CacheDB              string                  `json:"cacheDb"`
	WebRoot              string                  `json:"webRoot"`
	ListenAddr           string                  `json:"listenAddr"`
	AuthMode             AuthMode                `json:"authMode"`
	ExpectedGroups       map[string]string       `json:"expectedGroups"`
	DevTestAccounts      []DevAccount            `json:"devTestAccounts"`
	LockTTLSeconds       int                     `json:"lockTTLSeconds"`
	LockConfirmTimeoutSeconds int                `json:"lockConfirmTimeoutSeconds"`
	MaxVersionsPerDocument int                   `json:"maxVersionsPerDocument"`
	TempFileMaxAgeSeconds  int                   `json:"tempFileMaxAgeSeconds"`
	Tags                 map[string]string       `json:"tags"` // {"policy":"open"|"pre-approved"}
	PreApprovedTags      []string                `json:"preApprovedTags"`
	JobIntervals         JobIntervals            `json:"jobIntervalsSeconds"`
	LogLevel             string                  `json:"logLevel"`
	EnableHotReload      bool                     `json:"enableHotReload"`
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
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// validate checks all required fields and cross-field invariants (spec §7).
func (c *Config) validate() error {
	if c.LibraryFolder == "" {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("required")}
	}
	// Must exist and be a directory.
	fi, err := os.Stat(c.LibraryFolder)
	if err != nil {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not accessible: %w", err)}
	}
	if !fi.IsDir() {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not a directory")}
	}
	// Must exist and be writable (best-effort probe: create+delete a temp file).
	tmp, err := os.CreateTemp(c.LibraryFolder, ".config-probe-*")
	if err != nil {
		return &ValidationError{Field: "libraryFolder", Err: fmt.Errorf("not writable: %w", err)}
	}
	tmp.Close()
	os.Remove(tmp.Name())

	if c.CacheDB == "" {
		return &ValidationError{Field: "cacheDb", Err: fmt.Errorf("required")}
	}
	if filepath.Base(c.CacheDB) == "." || filepath.Base(c.CacheDB) == "/" {
		return &ValidationError{Field: "cacheDb", Err: fmt.Errorf("path has no filename: %s", c.CacheDB)}
	}

	if c.WebRoot == "" {
		return &ValidationError{Field: "webRoot", Err: fmt.Errorf("required")}
	}
	if fi, err := os.Stat(c.WebRoot); err != nil || !fi.IsDir() {
		return &ValidationError{Field: "webRoot", Err: fmt.Errorf("directory not found: %s", c.WebRoot)}
	}

	if c.ListenAddr == "" {
		return &ValidationError{Field: "listenAddr", Err: fmt.Errorf("required")}
	}

	switch c.AuthMode {
	case AuthModeIIS:
		if len(c.ExpectedGroups) == 0 {
			return &ValidationError{Field: "expectedGroups", Err: fmt.Errorf("required in iis mode")}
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
		c.JobIntervals.TempSweeper < 0 || c.JobIntervals.ImageCleanup < 0 ||
		c.JobIntervals.Reconciler < 0 || c.JobIntervals.CacheRebuilder < 0 {
		return &ValidationError{Field: "jobIntervalsSeconds", Err: fmt.Errorf("values must be >= 0")}
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return &ValidationError{Field: "logLevel", Err: fmt.Errorf("must be debug|info|warn|error")}
	}

	return nil
}

