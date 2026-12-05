// handlers_management.go implements the admin-only management endpoints
// (schedule status, manual invocation, and live configuration changes).
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/config"
	"github.com/mark-it-down/mark-it-down/internal/jobs"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/logging"
	"github.com/mark-it-down/mark-it-down/internal/tags"
	"github.com/mark-it-down/mark-it-down/internal/templates"
)

// MgmtDeps carries the collaborators needed by the management endpoints.
// Nil values make the endpoints return 503 (misconfiguration).
type MgmtDeps struct {
	Runner     *jobs.Runner
	Live       *jobs.Live
	LockMgr    *locks.Manager
	SystemLog  *logging.Logger
	ActionsLog *logging.Logger
	ConfigPath string
	// Tags carries the live system/mandatory tag registry (optional).
	Tags *tags.Registry
	// SystemTagsFile is the resolved path of the tags.txt file (optional).
	SystemTagsFile string
	// Live-tunable knobs (mirror the Deps fields; set by applyConfigChanges).
	RayomdPath             *AtomicString
	TemplatesDir           *AtomicString
	DefaultTemplate        *AtomicString
	MaxVersionsPerDocument *atomic.Int32
	MaxSupplementaryBytes  *atomic.Int64
}

// jobIntervalKeys are the jobIntervalsSeconds keys that are editable live.
var jobIntervalKeys = []string{"scanner", "lockReaper", "tempSweeper", "linkCleanup", "reconciler", "logPurging", "deletedPurge"}

// editableConfigKeys is the set of top-level properties the management page
// may edit. Properties whose changes require a restart (listenAddr,
// libraryFolder, cacheDb, webRoot, authMode, expectedGroups, devTestAccounts,
// preApprovedTags, tags) are intentionally absent.
var editableConfigKeys = []string{
	"jobIntervalsSeconds",
	"lockTTLSeconds",
	"lockConfirmTimeoutSeconds",
	"tempFileMaxAgeSeconds",
	"logLevel",
	"logRetentionDays",
	"importFolder",
	"importScanIntervalSeconds",
	"maxVersionsPerDocument",
	"systemTagsFile",
	"mandatoryTags",
	"templateDirectory",
	"defaultTemplate",
	"rayomdPath",
	"maxSupplementaryMiB",
	"deletedDocumentsRetentionDays",
	"jobDescriptions",
}

func (h *Handlers) mgmtRequired(w http.ResponseWriter, r *http.Request) bool {
	if roleFromRequest(r) != "admin" {
		writeError(w, http.StatusForbidden, "management interface requires the admin role")
		return false
	}
	if h.Deps.Mgmt == nil {
		writeError(w, http.StatusServiceUnavailable, "management service unavailable")
		return false
	}
	return true
}

// handleMgmtJobs returns GET /api/management/jobs — per-job runtime status.
func (h *Handlers) handleMgmtJobs(w http.ResponseWriter, r *http.Request) {
	if !h.mgmtRequired(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": h.Deps.Mgmt.Runner.Status()})
}

// handleMgmtJobsRun handles POST /api/management/jobs/{name}/run — manual
// invocation of one job.
func (h *Handlers) handleMgmtJobsRun(w http.ResponseWriter, r *http.Request, parts []string) {
	if !h.mgmtRequired(w, r) {
		return
	}
	if len(parts) != 4 || parts[0] != "management" || parts[1] != "jobs" || parts[3] != "run" {
		writeError(w, http.StatusBadRequest, "expected /api/management/jobs/<name>/run")
		return
	}
	name := parts[2]
	if !h.Deps.Mgmt.Runner.RunNow(name) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown job %q", name))
		return
	}
	// Record the manual invocation as a user action (best-effort).
	h.logAction(r, "job %s manually invoked", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// handleMgmtConfigGet returns GET /api/management/config — the editable subset
// of the current config (read from the file so we return the truth, not the
// in-memory snapshot).
func (h *Handlers) handleMgmtConfigGet(w http.ResponseWriter, r *http.Request) {
	if !h.mgmtRequired(w, r) {
		return
	}
	cfg, err := config.Load(h.Deps.Mgmt.ConfigPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load config: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": editableConfigSnapshot(cfg)})
}

// handleMgmtConfigPost applies config changes: validates, writes the file,
// then pushes the new values into the running system (no restart needed).
func (h *Handlers) handleMgmtConfigPost(w http.ResponseWriter, r *http.Request) {
	if !h.mgmtRequired(w, r) {
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "no properties supplied")
		return
	}
	// Reject any property the management page may not edit.
	allowed := map[string]bool{}
	for _, k := range editableConfigKeys {
		allowed[k] = true
	}
	for k := range body {
		if !allowed[k] {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("property %q is not editable via the management page (restart required)", k))
			return
		}
	}

	// Load the current config file as a raw map (preserve all other keys).
	raw, err := readJSONMap(h.Deps.Mgmt.ConfigPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read config file: "+err.Error())
		return
	}

	// Apply the editable properties.
	for k, v := range body {
		if k == "jobIntervalsSeconds" {
			m, ok := v.(map[string]any)
			if !ok {
				writeError(w, http.StatusBadRequest, "jobIntervalsSeconds must be an object")
				return
			}
			for nk := range m {
				if !isJobIntervalKey(nk) {
					writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown job interval %q", nk))
					return
				}
			}
			raw["jobIntervalsSeconds"] = mergeJobIntervals(raw, m)
			continue
		}
		if k == "jobDescriptions" {
			m, ok := v.(map[string]any)
			if !ok {
				writeError(w, http.StatusBadRequest, "jobDescriptions must be an object of job name to description")
				return
			}
			if len(m) > 50 {
				writeError(w, http.StatusBadRequest, "jobDescriptions may contain at most 50 entries")
				return
			}
			for nk, nv := range m {
				if _, ok := nv.(string); !ok {
					writeError(w, http.StatusBadRequest, fmt.Sprintf("jobDescriptions[%q] must be a string", nk))
					return
				}
			}
			raw[k] = m
			continue
		}
		// numbers are validated by config.Load after the merge; strings are
		// passed through (type errors are caught by config.Load).
		raw[k] = v
	}

	// Validate the merged config by loading it — this catches bad values
	// (types, ranges, path safety) before anything is written to disk.
	merged, err := json.Marshal(raw)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(h.Deps.Mgmt.ConfigPath), ".config-validate-*.json")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(merged); err != nil {
		tmp.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp.Close()
	cfg, err := config.Load(tmpName)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid configuration: "+err.Error())
		return
	}

	// Persist the validated config (write to temp file then atomic rename).
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	final, err := os.CreateTemp(filepath.Dir(h.Deps.Mgmt.ConfigPath), ".config-write-*.json")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	finalName := final.Name()
	defer os.Remove(finalName)
	if _, err := final.Write(out); err != nil {
		final.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	final.Close()
	if err := os.Rename(finalName, h.Deps.Mgmt.ConfigPath); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save config: "+err.Error())
		return
	}

	// Apply to the running system (no restart).
	h.applyConfigChanges(cfg)
	h.logAction(r, "configuration updated (%d property edits)", len(body))

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": editableConfigSnapshot(cfg)})
}

// applyConfigChanges pushes the validated config into the live system:
// intervals, temp-age, retention, locks, log level, import folder/interval.
func (h *Handlers) applyConfigChanges(cfg *config.Config) {
	live := h.Deps.Mgmt.Live
	// job intervals
	for name, secs := range map[string]int{
		"scanner":      cfg.JobIntervals.Scanner,
		"lockReaper":   cfg.JobIntervals.LockReaper,
		"tempSweeper":  cfg.JobIntervals.TempSweeper,
		"linkCleanup":  cfg.JobIntervals.LinkCleanup,
		"reconciler":   cfg.JobIntervals.Reconciler,
		"logPurging":   cfg.JobIntervals.LogPurging,
		"deletedPurge": cfg.JobIntervals.DeletedPurge,
	} {
		live.SetInterval(name, time.Duration(secs)*time.Second)
	}
	live.SetDeletedRetentionDays(cfg.DeletedDocumentsRetentionDays)
	// import scan interval (used by the import job)
	live.SetInterval("importer", time.Duration(cfg.ImportScanIntervalSeconds)*time.Second)
	live.SetTempMaxAge(time.Duration(cfg.TempFileMaxAgeSeconds) * time.Second)
	live.SetLogRetentionDays(cfg.LogRetentionDays)
	live.SetImportFolder(cfg.Resolve(cfg.ImportFolder))
	// locks
	if h.Deps.LockMgr != nil {
		h.Deps.LockMgr.SetTTL(time.Duration(cfg.LockTTLSeconds) * time.Second)
		h.Deps.LockMgr.SetConfirmWindow(time.Duration(cfg.LockConfirmTimeoutSeconds) * time.Second)
	}
	// log level
	lvl, err := logging.ParseLevel(cfg.LogLevel)
	if err == nil {
		if h.Deps.Mgmt.SystemLog != nil {
			h.Deps.Mgmt.SystemLog.SetLevel(lvl)
		}
		if h.Deps.Mgmt.ActionsLog != nil {
			h.Deps.Mgmt.ActionsLog.SetLevel(lvl)
		}
	}
	// live-tunable runtime knobs
	if h.Deps.Mgmt.RayomdPath != nil {
		h.Deps.Mgmt.RayomdPath.Set(cfg.Resolve(cfg.RayomdPath))
	}
	if h.Deps.Mgmt.TemplatesDir != nil {
		h.Deps.Mgmt.TemplatesDir.Set(cfg.Resolve(cfg.TemplateDirectory))
	}
	if h.Deps.Mgmt.DefaultTemplate != nil {
		h.Deps.Mgmt.DefaultTemplate.Set(cfg.DefaultTemplate)
	}
	if h.Deps.Mgmt.MaxVersionsPerDocument != nil {
		h.Deps.Mgmt.MaxVersionsPerDocument.Store(int32(cfg.MaxVersionsPerDocument))
	}
	if h.Deps.Mgmt.MaxSupplementaryBytes != nil {
		h.Deps.Mgmt.MaxSupplementaryBytes.Store(int64(cfg.MaxSupplementaryMiB) * 1024 * 1024)
	}
	if h.Deps.Mgmt.Tags != nil {
		_ = h.Deps.Mgmt.Tags.SetMandatory(cfg.MandatoryTags)
		if h.Deps.Mgmt.SystemTagsFile != "" {
			_ = h.Deps.Mgmt.Tags.LoadSystemFile(h.Deps.Mgmt.SystemTagsFile)
		}
	}
}

// mergeJobIntervals replaces provided keys in the existing jobIntervalsSeconds.
func mergeJobIntervals(raw map[string]any, provided map[string]any) map[string]any {
	cur := map[string]any{}
	if existing, ok := raw["jobIntervalsSeconds"].(map[string]any); ok {
		for k, v := range existing {
			cur[k] = v
		}
	}
	for k, v := range provided {
		cur[k] = v
	}
	return cur
}

func isJobIntervalKey(k string) bool {
	for _, key := range jobIntervalKeys {
		if k == key {
			return true
		}
	}
	return false
}

// editableConfigSnapshot extracts the editable subset from a loaded Config.
func editableConfigSnapshot(cfg *config.Config) map[string]any {
	return map[string]any{
		"jobIntervalsSeconds": map[string]int{
			"scanner":      cfg.JobIntervals.Scanner,
			"lockReaper":   cfg.JobIntervals.LockReaper,
			"tempSweeper":  cfg.JobIntervals.TempSweeper,
			"linkCleanup":  cfg.JobIntervals.LinkCleanup,
			"reconciler":   cfg.JobIntervals.Reconciler,
			"logPurging":   cfg.JobIntervals.LogPurging,
			"deletedPurge": cfg.JobIntervals.DeletedPurge,
		},
		"lockTTLSeconds":                cfg.LockTTLSeconds,
		"lockConfirmTimeoutSeconds":     cfg.LockConfirmTimeoutSeconds,
		"tempFileMaxAgeSeconds":         cfg.TempFileMaxAgeSeconds,
		"logLevel":                      cfg.LogLevel,
		"logRetentionDays":              cfg.LogRetentionDays,
		"importFolder":                  cfg.ImportFolder,
		"importScanIntervalSeconds":     cfg.ImportScanIntervalSeconds,
		"jobDescriptions":               cfg.JobDescriptions,
		"maxVersionsPerDocument":        cfg.MaxVersionsPerDocument,
		"systemTagsFile":                cfg.SystemTagsFile,
		"mandatoryTags":                 cfg.MandatoryTags,
		"templateDirectory":             cfg.TemplateDirectory,
		"defaultTemplate":               cfg.DefaultTemplate,
		"rayomdPath":                    cfg.RayomdPath,
		"maxSupplementaryMiB":           cfg.MaxSupplementaryMiB,
		"deletedDocumentsRetentionDays": cfg.DeletedDocumentsRetentionDays,
	}
}

// readJSONMap loads a JSON file as a map (keys preserved, all fields kept).
func readJSONMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// templatesDir returns the configured templates directory, or an error if it
// is not set up.
func (h *Handlers) templatesDir() (string, error) {
	if h.Deps.Mgmt == nil || h.Deps.Mgmt.TemplatesDir == nil {
		return "", fmt.Errorf("templates not available")
	}
	dir := h.Deps.Mgmt.TemplatesDir.String()
	if dir == "" {
		return "", fmt.Errorf("templates not available")
	}
	return dir, nil
}

// handleMgmtTemplatesList handles GET /api/management/templates.
func (h *Handlers) handleMgmtTemplatesList(w http.ResponseWriter, r *http.Request) {
	if !h.mgmtRequired(w, r) {
		return
	}
	dir, err := h.templatesDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	templates, err := templates.List(dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
}

// handleMgmtTemplateGet handles GET /api/management/templates/{name} — one
// template's full content (admin-only).
func (h *Handlers) handleMgmtTemplateGet(w http.ResponseWriter, r *http.Request, parts []string) {
	if !h.mgmtRequired(w, r) {
		return
	}
	if len(parts) != 3 {
		writeError(w, http.StatusBadRequest, "expected /api/management/templates/{name}")
		return
	}
	dir, err := h.templatesDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	name := parts[2]
	content, err := templates.Load(dir, name)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	sc := templates.Meta(dir, name)
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "label": strings.TrimSuffix(name, filepath.Ext(name)), "displayName": sc.Name, "content": content, "prefix": sc.Prefix, "color": sc.Color})
}

// handleMgmtTemplateSave handles PUT /api/management/templates/{name} —
// overwrites an existing template with the supplied content and replaces the
// sidecar metadata (displayName/prefix/color). Sidecar semantics mirror
// create: the PUT replaces the whole sidecar from the three fields — omit a
// field (or send null) to clear it; omitting all three removes the sidecar.
func (h *Handlers) handleMgmtTemplateSave(w http.ResponseWriter, r *http.Request, parts []string) {
	if !h.mgmtRequired(w, r) {
		return
	}
	if len(parts) != 3 {
		writeError(w, http.StatusBadRequest, "expected /api/management/templates/{name}")
		return
	}
	dir, err := h.templatesDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	var body struct {
		Content     string  `json:"content"`
		DisplayName *string `json:"displayName"`
		Prefix      *string `json:"prefix"`
		Color       *string `json:"color"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := parts[2]
	if err := templates.Save(dir, name, body.Content); err != nil {
		status := http.StatusUnprocessableEntity
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	// Replace the sidecar from the three fields (null/omitted clears).
	displayName, prefix, color := "", "", ""
	if body.DisplayName != nil {
		displayName = *body.DisplayName
	}
	if body.Prefix != nil {
		prefix = *body.Prefix
	}
	if body.Color != nil {
		color = *body.Color
	}
	if err := templates.WriteMeta(dir, name, displayName, prefix, color); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	h.logAction(r, "template updated: %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "saved": true,
		"displayName": strings.TrimSpace(displayName), "prefix": strings.TrimSpace(prefix), "color": strings.ToLower(strings.TrimSpace(color))})
}

// handleMgmtTemplatesCreate handles POST /api/management/templates — creates
// a new template file (auto-named when omitted) with the supplied content,
// plus the optional sidecar metadata (display prefix + pastel colour).
func (h *Handlers) handleMgmtTemplatesCreate(w http.ResponseWriter, r *http.Request) {
	if !h.mgmtRequired(w, r) {
		return
	}
	dir, err := h.templatesDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	var body struct {
		Name        string `json:"name"`
		Content     string `json:"content"`
		DisplayName string `json:"displayName"`
		Prefix      string `json:"prefix"`
		Color       string `json:"color"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name, err := templates.CreateWithMeta(dir, body.Name, body.Content, body.DisplayName, body.Prefix, body.Color)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	h.logAction(r, "template created: %s", name)
	writeJSON(w, http.StatusCreated, map[string]any{"name": name, "label": strings.TrimSuffix(name, filepath.Ext(name)), "displayName": strings.TrimSpace(body.DisplayName), "prefix": strings.TrimSpace(body.Prefix), "color": strings.ToLower(strings.TrimSpace(body.Color)), "created": true})
}

// handleMgmtTemplateDelete handles DELETE /api/management/templates/{name} —
// removes the template file together with its sidecar metadata (admin-only).
// Documents created from the template are unaffected.
func (h *Handlers) handleMgmtTemplateDelete(w http.ResponseWriter, r *http.Request, parts []string) {
	if !h.mgmtRequired(w, r) {
		return
	}
	if len(parts) != 3 {
		writeError(w, http.StatusBadRequest, "expected /api/management/templates/{name}")
		return
	}
	dir, err := h.templatesDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	name := parts[2]
	if err := templates.Delete(dir, name); err != nil {
		status := http.StatusUnprocessableEntity
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	h.logAction(r, "template deleted: %s", name)
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "deleted": true})
}

// handleManagement routes /api/management/*.
func (h *Handlers) handleManagement(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) == 2 && parts[1] == "jobs" && r.Method == http.MethodGet {
		h.handleMgmtJobs(w, r)
		return
	}
	if len(parts) == 4 && parts[1] == "jobs" && parts[3] == "run" && r.Method == http.MethodPost {
		h.handleMgmtJobsRun(w, r, parts)
		return
	}
	if len(parts) == 2 && parts[1] == "templates" {
		if r.Method == http.MethodGet {
			h.handleMgmtTemplatesList(w, r)
			return
		}
		if r.Method == http.MethodPost {
			h.handleMgmtTemplatesCreate(w, r)
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if len(parts) == 3 && parts[1] == "templates" {
		if r.Method == http.MethodGet {
			h.handleMgmtTemplateGet(w, r, parts)
			return
		}
		if r.Method == http.MethodPut {
			h.handleMgmtTemplateSave(w, r, parts)
			return
		}
		if r.Method == http.MethodDelete {
			h.handleMgmtTemplateDelete(w, r, parts)
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if len(parts) == 2 && parts[1] == "config" {
		if r.Method == http.MethodGet {
			h.handleMgmtConfigGet(w, r)
			return
		}
		if r.Method == http.MethodPost {
			h.handleMgmtConfigPost(w, r)
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeError(w, http.StatusNotFound, "unknown management endpoint")
}
