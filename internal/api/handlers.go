// handlers.go implements the JSON API endpoints (spec §8).
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/logging"

	"github.com/mark-it-down/mark-it-down/internal/export"
	"github.com/mark-it-down/mark-it-down/internal/templates"

	"github.com/mark-it-down/mark-it-down/internal/images"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
	"github.com/mark-it-down/mark-it-down/internal/search"
	"github.com/mark-it-down/mark-it-down/internal/supplementary"
	"github.com/mark-it-down/mark-it-down/internal/tags"
	"github.com/mark-it-down/mark-it-down/internal/versioning"
	"net/url"

	"github.com/mark-it-down/mark-it-down/internal/auth"
)

// AtomicString is a goroutine-safe string holder so the management page can
// update configuration values live without restarting the server.
type AtomicString struct{ v atomic.Value }

func (a *AtomicString) String() string {
	if a == nil {
		return ""
	}
	if s, ok := a.v.Load().(string); ok {
		return s
	}
	return ""
}

func (a *AtomicString) Set(s string) {
	if a == nil {
		return
	}
	a.v.Store(s)
}

func lockManager(h *Handlers) *locks.Manager {
	if h.Deps.LockMgr != nil {
		return h.Deps.LockMgr
	}
	return locks.New(30*time.Minute, 5*time.Minute)
}

// logAction records a user action to the actions log (best-effort).
func (h *Handlers) logAction(r *http.Request, format string, args ...any) {
	if h.Deps.ActionsLog == nil {
		return
	}
	args = append([]any{actorFromRequest(r)}, args...)
	h.Deps.ActionsLog.Info("user %s: "+format, args...)
}

func actorFromRequest(r *http.Request) string {
	if r == nil {
		return "api"
	}
	if c, err := auth.ClaimsFromRequest(r); err == nil && c.Username != "" {
		return c.Username
	}
	return "api"
}

func roleFromRequest(r *http.Request) auth.Role {
	if r == nil {
		return ""
	}
	c, err := auth.ClaimsFromRequest(r)
	if err != nil {
		return ""
	}
	return c.Role
}

// requireActor validates that the caller holds a known identity (dev claims)
// and at least the `min` role. Unauthenticated callers (no/invalid
// X-Dev-User header) get 401; callers below the role floor get 403.
// It returns the acting username for attribution.
func (h *Handlers) requireActor(w http.ResponseWriter, r *http.Request, min auth.Role) (string, bool) {
	c, err := auth.Guard(r, min)
	if err != nil {
		if _, cerr := auth.ClaimsFromRequest(r); cerr != nil {
			writeError(w, http.StatusUnauthorized, "authentication required (select a dev account)")
		} else {
			writeError(w, http.StatusForbidden, err.Error())
		}
		return "", false
	}
	return c.Username, true
}

// lockConflict enforces document checkouts on content mutations: if the
// document is checked out by another actor (and the lock has not expired),
// the mutation is rejected with 409. Viewers are already rejected by
// requireActor before this is reached.
func (h *Handlers) lockConflict(w http.ResponseWriter, id, actor string) bool {
	m := lockManager(h)
	if lock := m.Current(id); lock != nil && lock.LockedBy != actor && !m.IsExpired(id) {
		writeError(w, http.StatusConflict,
			fmt.Sprintf("document is checked out by %s (expires %s)", lock.LockedBy, lock.LockExpiresAt.Format(time.RFC3339)))
		return false
	}
	return true
}

// Deps are the services handlers depend on (injected by cmd/server).
type Deps struct {
	Library *library.Library
	// Meta is used for meta.json persistence (injected to keep handlers small).
	// Callers wire it; nil for skeleton phases.
	Meta *MetaService
	// LockMgr is the lock manager (injected by cmd/server).
	LockMgr *locks.Manager
	// Accounts is the dev-mode account list used by GET /api/auth/accounts.
	Accounts []auth.DevAccount
	// ActionsLog is the user-actions logger (daily timestamped files). Optional.
	ActionsLog *logging.Logger
	// Mgmt carries the management-page collaborators. Optional.
	Mgmt *MgmtDeps
	// RayomdPath is the resolved path to the rayomd executable used for PDF
	// export. Empty disables the PDF download option.
	RayomdPath *AtomicString
	// TemplatesDir is the resolved directory containing markdown templates.
	TemplatesDir *AtomicString
	// DefaultTemplate is the configured default template name (plain .md file
	// name, or empty for "Blank").
	DefaultTemplate *AtomicString
	// Tags carries the live system/mandatory tag sets (loaded from tags.txt at
	// startup and refreshed via the management page). Optional.
	Tags *tags.Registry
	// MaxVersionsPerDocument is the live per-document version cap used when
	// pruning history after a commit. nil = keep all versions.
	MaxVersionsPerDocument *atomic.Int32
	// MaxSupplementaryBytes is the live cap on a single supplementary upload
	// (bytes). nil = package default (25 MiB).
	MaxSupplementaryBytes *atomic.Int64
	// RequireAuth turns on claim enforcement: when true, every /api request
	// except /api/health and /api/auth/* must carry valid dev claims, and
	// mutating endpoints additionally require the appropriate role. Dev mode
	// sets this; IIS mode (claims injected by the web server) leaves it false.
	RequireAuth bool
}

// MetaService wraps metadata load/save for a document (injected).
type MetaService struct {
	PreApprovedTags []string
	TagsPolicy      string // "open" | "pre-approved"
}

// Handlers serves /api/* routes.
type Handlers struct {
	Deps
}

// NewHandlers builds a handler set.
func NewHandlers(d Deps) *Handlers { return &Handlers{Deps: d} }

// Handle is the router for all /api/* routes.
func (h *Handlers) Handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api")
	parts := strings.Split(strings.Trim(path, "/"), "/")

	// GET /api/health
	if path == "/health" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	// Claim gate: in auth-enforcing mode every other endpoint requires a
	// known identity (the user-switcher endpoints under /api/auth stay open
	// so the switcher itself can load before an account is chosen).
	if h.Deps.RequireAuth && parts[0] != "auth" {
		if _, err := auth.ClaimsFromRequest(r); err != nil {
			writeError(w, http.StatusUnauthorized, "authentication required (select a dev account)")
			return
		}
	}

	// GET /api/templates — available markdown templates + configured default
	if parts[0] == "templates" && len(parts) == 1 && r.Method == http.MethodGet {
		h.listTemplates(w, r)
		return
	}

	// GET /api/tags — system tags + mandatory tags + existing tags (for suggestions)
	if parts[0] == "tags" && len(parts) == 1 && r.Method == http.MethodGet {
		h.listTags(w, r)
		return
	}

	// GET /api/export/options — which export formats are available
	if parts[0] == "export" && len(parts) == 2 && parts[1] == "options" && r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"pdf": export.PDFAvailable(h.Deps.RayomdPath.String())})
		return
	}

	// /api/documents
	if parts[0] == "documents" {
		h.handleDocuments(w, r, parts)
		return
	}

	// /api/search
	if parts[0] == "search" {
		h.handleSearch(w, r)
		return
	}

	// /api/config/locks
	if parts[0] == "config" && len(parts) == 2 && parts[1] == "locks" && r.Method == http.MethodGet {
		m := lockManager(h)
		writeJSON(w, http.StatusOK, map[string]any{
			"ttlSeconds":           int(m.TTL().Seconds()),
			"confirmWindowSeconds": int(m.ConfirmWindow().Seconds()),
		})
		return
	}

	// /api/management/... (admin-only)
	if parts[0] == "management" {
		h.handleManagement(w, r, parts)
		return
	}

	// /api/auth/...
	if parts[0] == "auth" {
		h.handleAuth(w, r, parts)
		return
	}

	// /api/admin/...
	if parts[0] == "admin" {
		h.handleAdmin(w, r, parts)
		return
	}

	writeError(w, http.StatusNotFound, "unknown endpoint")
}

func (h *Handlers) handleDocuments(w http.ResponseWriter, r *http.Request, parts []string) {
	// /api/documents
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			h.listDocuments(w, r)
		case http.MethodPost:
			h.createDocument(w, r)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	// /api/documents/{id}
	id := parts[1]
	if len(parts) == 2 {
		switch r.Method {
		case http.MethodGet:
			h.getDocument(w, r, id)
		case http.MethodPut:
			h.updateDocument(w, r, id)
		case http.MethodPatch:
			h.updateMeta(w, r, id)
		case http.MethodDelete:
			h.deleteDocument(w, r, id)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	// /api/documents/{id}/restore — admin
	if len(parts) == 3 && parts[2] == "restore" && r.Method == http.MethodPost {
		h.restoreDocument(w, r, id)
		return
	}
	// /api/documents/{id}/permanent — admin permanent delete
	if len(parts) == 3 && parts[2] == "permanent" && r.Method == http.MethodDelete {
		h.permanentDeleteDocument(w, r, id)
		return
	}
	// /api/documents/{id}/history/...
	if parts[2] == "history" {
		if len(parts) == 3 && r.Method == http.MethodGet {
			h.listHistory(w, r, id)
			return
		}
		if len(parts) >= 4 && r.Method == http.MethodGet {
			h.getVersion(w, r, id, parts[3])
			return
		}
		if len(parts) >= 4 && r.Method == http.MethodPost && len(parts) == 5 && parts[4] == "restore" {
			h.restoreVersion(w, r, id, parts[3])
			return
		}
		writeError(w, http.StatusNotFound, "unknown history endpoint")
		return
	}
	// /api/documents/{id}/lock
	if parts[2] == "lock" {
		h.handleLock(w, r, id, parts)
		return
	}
	// /api/documents/{id}/supplementary/...
	if parts[2] == "supplementary" {
		h.handleSupplementary(w, r, id, parts)
		return
	}
	// /api/documents/{id}/temp
	if parts[2] == "temp" {
		h.handleTemp(w, r, id, parts)
		return
	}
	// /api/documents/{id}/images/...
	if parts[2] == "images" {
		h.handleImages(w, r, id, parts)
		return
	}
	// /api/documents/{id}/download?format=md|html
	if parts[2] == "download" {
		h.handleDownload(w, r, id)
		return
	}
	writeError(w, http.StatusNotFound, "unknown endpoint")
}

// searchableDocs loads every document (live, or trashed when `deleted`) into
// a search.Doc (body, first paragraph, image descriptions) for text/filter
// search. Best-effort: unreadable docs are skipped rather than aborting the
// query.
func (h *Handlers) searchableDocs(deleted bool) []search.Doc {
	var ids []string
	var err error
	if deleted {
		ids, err = library.ListDeleted(h.Library.Root)
	} else {
		ids, err = h.Library.List()
	}
	if err != nil {
		return nil
	}
	docs := make([]search.Doc, 0, len(ids))
	for _, id := range ids {
		folder, err := h.resolveDocFolder(id, deleted)
		if err != nil {
			continue
		}
		// Tolerant load: documents must stay searchable even when their tags
		// predate a policy change; only unreadable metadata skips a document.
		meta, err := metadata.LoadTolerant(folder)
		if err != nil {
			continue
		}
		body, _ := os.ReadFile(filepath.Join(folder, "current.md"))
		descs := []string{}
		imgDir := filepath.Join(folder, "images")
		entries, _ := os.ReadDir(imgDir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			imageID := strings.TrimSuffix(e.Name(), ".json")
			sc, err := images.ReadSidecar(imgDir, imageID)
			if err != nil || sc == nil {
				continue
			}
			if d := strings.TrimSpace(sc.Description); d != "" {
				descs = append(descs, d)
			}
		}
		docs = append(docs, search.Doc{
			ID:             id,
			Title:          meta.Title,
			Description:    meta.Description,
			TemplatePrefix: meta.TemplatePrefix,
			TemplateID:     meta.TemplateID,
			Authors:        []string{meta.CreatedBy, meta.UpdatedBy},
			Tags:           meta.Tags,
			CreatedAt:      meta.CreatedAt.Format(time.RFC3339),
			UpdatedAt:      meta.UpdatedAt.Format(time.RFC3339),
			UpdatedBy:      meta.UpdatedBy,
			Body:           string(body),
			FirstPara:      firstParagraph(string(body)),
			ImageDescs:     descs,
		})
	}
	return docs
}

func firstParagraph(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// skip markdown headings — treat the first prose line as the paragraph
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		// skip image-only lines
		if strings.HasPrefix(trimmed, "![") {
			continue
		}
		return trimmed
	}
	return ""
}

// dateFilterError validates the from/to query parameters: each must be a
// plain YYYY-MM-DD date, and from must not be after to.
func dateFilterError(q url.Values) string {
	const layout = "2006-01-02"
	from, to := q.Get("from"), q.Get("to")
	var fd, td time.Time
	var err error
	if from != "" {
		if fd, err = time.Parse(layout, from); err != nil {
			return "from must be a YYYY-MM-DD date"
		}
	}
	if to != "" {
		if td, err = time.Parse(layout, to); err != nil {
			return "to must be a YYYY-MM-DD date"
		}
	}
	if from != "" && to != "" && fd.After(td) {
		return "from must not be after to"
	}
	return ""
}

// filteredDocuments applies the metadata filters + token text search and
// returns the documents in API shape. Shared by listDocuments and handleSearch.
func (h *Handlers) filteredDocuments(q url.Values, deleted bool) []map[string]any {
	src := h.searchableDocs(deleted)
	filters := search.Filters{
		Tags:   q["tag"],
		Author: q.Get("author"),
		After:  q.Get("from"),
		Before: q.Get("to"),
	}
	if filters.After != "" {
		filters.After += "T00:00:00Z"
	}
	if filters.Before != "" {
		filters.Before += "T23:59:59Z"
	}
	var matching []search.Doc
	for _, d := range src {
		if search.MatchesFilters(d, filters) {
			matching = append(matching, d)
		}
	}
	query := q.Get("q")
	if strings.TrimSpace(query) != "" {
		matching = search.TokenSearch(matching, query)
	}
	docs := make([]map[string]any, 0, len(matching))
	colorCache := map[string]string{}
	for _, d := range matching {
		doc := map[string]any{
			"id":        d.ID,
			"title":     d.Title,
			"tags":      d.Tags,
			"createdAt": d.CreatedAt,
			"updatedAt": d.UpdatedAt,
			"updatedBy": d.UpdatedBy,
		}
		if d.Description != "" {
			doc["description"] = d.Description
		}
		if d.TemplatePrefix != "" {
			doc["templatePrefix"] = d.TemplatePrefix
		}
		if d.TemplateID != "" {
			doc["templateId"] = d.TemplateID
			if c := h.templateColor(d.TemplateID, colorCache); c != "" {
				doc["templateColor"] = c
			}
		}
		docs = append(docs, doc)
	}
	return docs
}

// templateColor resolves a template's sidecar colour (#rrggbb) for a document
// listing, caching per template name within one call. Empty when the document
// has no template, the template is gone, or the template has no colour.
func (h *Handlers) templateColor(templateID string, cache map[string]string) string {
	if templateID == "" || h.Deps.TemplatesDir == nil {
		return ""
	}
	if c, ok := cache[templateID]; ok {
		return c
	}
	c := templates.Meta(h.Deps.TemplatesDir.String(), templateID).Color
	cache[templateID] = c
	return c
}

func (h *Handlers) listDocuments(w http.ResponseWriter, r *http.Request) {
	// Deleted documents are admin-only: the query param is rejected for roles
	// without the admin capability.
	deleted := r.URL.Query().Get("deleted") == "1" || r.URL.Query().Get("deleted") == "true"
	if deleted && roleFromRequest(r) != "admin" {
		writeError(w, http.StatusForbidden, "the deleted-documents view is restricted to admins")
		return
	}
	vals := r.URL.Query()
	if msg := dateFilterError(vals); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	docs := h.filteredDocuments(vals, deleted)
	// most recently edited first
	sort.Slice(docs, func(i, j int) bool {
		ui, _ := docs[i]["updatedAt"].(string)
		uj, _ := docs[j]["updatedAt"].(string)
		if ui != uj {
			return ui > uj
		}
		idI, _ := docs[i]["id"].(string)
		idJ, _ := docs[j]["id"].(string)
		return idI < idJ
	})
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (h *Handlers) listTemplates(w http.ResponseWriter, r *http.Request) {
	tl, err := templates.List(h.Deps.TemplatesDir.String())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": tl, "defaultTemplate": h.Deps.DefaultTemplate.String()})
}

func (h *Handlers) createDocument(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.requireActor(w, r, auth.RoleEditor)
	if !ok {
		return
	}
	var body struct {
		ID          string   `json:"id"`
		Title       string   `json:"title"`
		Content     string   `json:"content"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		Template    string   `json:"template"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		writeError(w, http.StatusUnprocessableEntity, "id required")
		return
	}
	if strings.TrimSpace(body.Template) != "" {
		content, err := templates.Load(h.Deps.TemplatesDir.String(), body.Template)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "template: "+err.Error())
			return
		}
		body.Content = content
	}
	id, err := h.Library.Create(body.ID, body.Content)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	// Persist meta.json
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		// Undo the create — never leave a meta-less document folder behind.
		h.Library.Delete(id)
		writeError(w, http.StatusInternalServerError, "failed to resolve document folder: "+err.Error())
		return
	}
	meta := metadata.New(id, body.Title, actor)
	meta.Tags = body.Tags
	meta.Description = strings.TrimSpace(body.Description)
	if strings.TrimSpace(body.Template) != "" {
		meta.TemplatePrefix = templates.Prefix(h.Deps.TemplatesDir.String(), body.Template)
		meta.TemplateID = body.Template
	}
	if err := meta.Validate(h.Meta.PreApprovedTags, h.Meta.TagsPolicy); err != nil {
		// Revert the create on invalid meta
		h.Library.Delete(id)
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := meta.Save(folder); err != nil {
		// Undo the create — never leave a meta-less document folder behind.
		h.Library.Delete(id)
		writeError(w, http.StatusInternalServerError, "failed to save meta: "+err.Error())
		return
	}
	h.logAction(r, "document created: %s", id)
	resp := map[string]any{"id": id, "title": meta.Title, "description": meta.Description, "templatePrefix": meta.TemplatePrefix}
	if meta.TemplateID != "" {
		resp["templateId"] = meta.TemplateID
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (h *Handlers) getDocument(w http.ResponseWriter, r *http.Request, id string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Deleted documents are admin-only; anyone else gets the same 404 as for a
	// missing document (no information about the trash state leaks).
	folder, err := library.ResolveExisting(h.Library.Root, id)
	deleted := false
	if err != nil {
		trashFolder, trashErr := library.ResolveTrashExisting(h.Library.Root, id)
		if trashErr != nil {
			writeError(w, http.StatusNotFound, fmt.Sprintf("document %q not found", id))
			return
		}
		folder = trashFolder
		deleted = true
		if roleFromRequest(r) != "admin" {
			writeError(w, http.StatusNotFound, fmt.Sprintf("document %q not found", id))
			return
		}
	}
	content, err := os.ReadFile(filepath.Join(folder, "current.md"))
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	// Tolerant load: a document must still render when its tags predate a
	// policy change; a genuinely unreadable meta.json is a clear 500.
	meta, err := metadata.LoadTolerant(folder)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "metadata unreadable: "+err.Error())
		return
	}
	tempExists := false
	if !deleted {
		if hastemp, _, err := library.HasTemp(h.Library.Root, id); err == nil {
			tempExists = hastemp
		}
	}
	doc := map[string]any{
		"id":    id,
		"title": meta.Title,
		"tags":  meta.Tags,
		"body":  string(content),
		"temp":  tempExists,
	}
	if meta.Description != "" {
		doc["description"] = meta.Description
	}
	if meta.TemplatePrefix != "" {
		doc["templatePrefix"] = meta.TemplatePrefix
	}
	if meta.TemplateID != "" {
		doc["templateId"] = meta.TemplateID
		if c := h.templateColor(meta.TemplateID, map[string]string{}); c != "" {
			doc["templateColor"] = c
		}
	}
	if tempExists {
		if info, found, err := library.TempInfo(h.Library.Root, id); err == nil && found && info != nil {
			if info.User != "" {
				doc["tempUser"] = info.User
			}
			if !info.UpdatedAt.IsZero() {
				doc["tempLastUpdatedAt"] = info.UpdatedAt
			}
		}
	}
	if meta.UpdatedAt.IsZero() {
		// no timestamps available — omit rather than show a zero date
	} else {
		doc["createdAt"] = meta.CreatedAt
		doc["updatedAt"] = meta.UpdatedAt
		doc["updatedBy"] = meta.UpdatedBy
	}
	if deleted {
		doc["deleted"] = true
		if meta.DeletedAt != nil {
			doc["deletedAt"] = meta.DeletedAt
		}
	} else if meta.LockedBy != "" && meta.LockExpiresAt != nil && meta.LockExpiresAt.After(time.Now()) {
		doc["lockedBy"] = meta.LockedBy
		doc["lockExpiresAt"] = meta.LockExpiresAt
	}
	if info, err := supplementary.List(filepath.Join(folder, "supplementary")); err == nil {
		doc["supplementary"] = info
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handlers) updateDocument(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := h.requireActor(w, r, auth.RoleEditor)
	if !ok {
		return
	}
	var body struct {
		Content       *string  `json:"content"`
		Comment       string   `json:"comment"` // required for commit (spec §5.1)
		Title         string   `json:"title"`
		Tags          []string `json:"tags"`
		BaseUpdatedAt string   `json:"baseUpdatedAt"` // optimistic concurrency (RFC 3339)
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	if !h.lockConflict(w, id, actor) {
		return
	}
	// Validate commit inputs BEFORE writing anything: a PUT is a version
	// commit, so a comment is mandatory and the content must be supplied
	// explicitly (metadata-only edits go through PATCH). A title-only PUT
	// must never wipe current.md.
	if strings.TrimSpace(body.Comment) == "" {
		writeError(w, http.StatusUnprocessableEntity, "change comment required for a commit")
		return
	}
	if body.Content == nil {
		writeError(w, http.StatusUnprocessableEntity, "content required (use PATCH for metadata-only edits)")
		return
	}
	content := *body.Content
	// Load and validate the metadata BEFORE writing anything: a rejected
	// commit must not leave current.md or a history snapshot changed.
	meta, err := metadata.LoadTolerant(folder)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "metadata unreadable: "+err.Error())
		return
	}
	// Optimistic concurrency: when the client reports the document state it
	// checked out from, a mismatch means someone committed in between —
	// reject rather than silently clobber their version. Optional this
	// release (grace); the frontend always sends it.
	if base := strings.TrimSpace(body.BaseUpdatedAt); base != "" {
		baseTime, perr := time.Parse(time.RFC3339, base)
		if perr != nil {
			writeError(w, http.StatusBadRequest, "baseUpdatedAt must be an RFC 3339 timestamp")
			return
		}
		if !baseTime.UTC().Equal(meta.UpdatedAt.UTC()) {
			writeError(w, http.StatusConflict,
				"the document was modified since your checkout — reload before committing")
			return
		}
	}
	if body.Title != "" {
		meta.Title = body.Title
	}
	if body.Tags != nil {
		meta.Tags = body.Tags
	}
	if err := meta.Validate(h.Meta.PreApprovedTags, h.Meta.TagsPolicy); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.mandatoryError(meta.Tags); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Commit: write current.md + version record.
	if _, err := h.Library.Update(id, content); err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	ts, err := versioning.Commit(filepath.Join(folder, "history"), id, content, actor, body.Comment)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Prune old versions beyond the configured per-document cap (best-effort).
	if h.Deps.MaxVersionsPerDocument != nil {
		if max := int(h.Deps.MaxVersionsPerDocument.Load()); max >= 1 {
			if _, err := versioning.Prune(filepath.Join(folder, "history"), max); err != nil {
				// Pruning is non-fatal; log nothing and move on.
				_ = err
			}
		}
	}
	// Persist metadata
	meta.ApplyUpdated(actor)
	if err := meta.Save(folder); err != nil {
		// The version is committed (the snapshot record carries the truth);
		// only the attribution/timestamp sidecar is stale. Make it visible.
		h.logAction(r, "WARNING: commit %s succeeded but meta save failed: %v", id, err)
		writeError(w, http.StatusInternalServerError, "failed to save meta: "+err.Error())
		return
	}
	h.logAction(r, "document committed: %s (version %s)", id, ts)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "version": ts})
}

// updateMeta handles PATCH /api/documents/{id} — metadata-only edits
// (title/status/tags). Does NOT write a version snapshot; content commits
// go through PUT. Requires no comment.
func (h *Handlers) updateMeta(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := h.requireActor(w, r, auth.RoleEditor)
	if !ok {
		return
	}
	var body struct {
		Title       string   `json:"title"`
		Description *string  `json:"description"`
		Tags        []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if strings.TrimSpace(body.Title) == "" && body.Tags == nil && body.Description == nil {
		writeError(w, http.StatusBadRequest, "title, tags or description required")
		return
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	meta, err := metadata.LoadTolerant(folder)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "metadata unreadable: "+err.Error())
		return
	}
	if strings.TrimSpace(body.Title) != "" {
		meta.Title = strings.TrimSpace(body.Title)
	}
	if body.Description != nil {
		meta.Description = strings.TrimSpace(*body.Description)
	}
	if body.Tags != nil {
		meta.Tags = body.Tags
	}
	meta.ApplyUpdated(actor)
	if err := meta.Validate(h.Meta.PreApprovedTags, h.Meta.TagsPolicy); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.mandatoryError(meta.Tags); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := meta.Save(folder); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.logAction(r, "document metadata updated: %s", id)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":             id,
		"title":          meta.Title,
		"tags":           meta.Tags,
		"description":    meta.Description,
		"templatePrefix": meta.TemplatePrefix,
	})
}

// deleteDocument moves a live document into the trash (`__DELETED__`). The
// document is never permanently removed here — only the admin "Permanently
// delete" action and the scheduled purge job can remove it for good. Any
// checkout held at the time is force-released and cleared from the metadata.
func (h *Handlers) deleteDocument(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := h.requireActor(w, r, auth.RoleEditor)
	if !ok {
		return
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := library.ResolveExisting(h.Library.Root, id); err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	// Release any in-memory lock, purge the scratch version, then move the
	// document to the trash. The scratch is purged deliberately: restoring a
	// deleted document does not bring it back (a purge failure must not
	// block the delete — the sweeper/purge job handles leftovers).
	if h.Deps.LockMgr != nil {
		h.Deps.LockMgr.ForceRelease(id)
	}
	if err := library.PurgeTemp(h.Library.Root, id); err != nil {
		h.logAction(r, "WARNING: scratch purge failed while deleting %s: %v", id, err)
	}
	if _, err := h.Library.MoveToTrash(id); err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	// Stamp the deletion time best-effort: a corrupt or missing meta.json
	// must not fail the move. The purge job falls back to the folder's mtime
	// for documents without a deletedAt stamp.
	if trashFolder, err := library.ResolveTrashExisting(h.Library.Root, id); err == nil {
		if meta, merr := metadata.LoadTolerant(trashFolder); merr == nil {
			now := time.Now().UTC()
			meta.DeletedAt = &now
			meta.LockedBy = ""
			meta.LockedAt = nil
			meta.LockExpiresAt = nil
			meta.ApplyUpdated(actor)
			_ = meta.Save(trashFolder)
		}
	}
	h.logAction(r, "document moved to trash: %s", id)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

// restoreDocument moves a trashed document back into the live library.
// Admin-only. The deletion marker is cleared from the metadata.
func (h *Handlers) restoreDocument(w http.ResponseWriter, r *http.Request, id string) {
	if roleFromRequest(r) != "admin" {
		writeError(w, http.StatusForbidden, "restoring deleted documents requires the admin role")
		return
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveTrashExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("document %q not found in trash", id))
		return
	}
	// Clear the deletion marker before the move. Tolerant load: a restore
	// must never be blocked (or silently skip the marker clear) by a
	// policy-violating or otherwise stale meta.json — leaving deletedAt set
	// would let the purge job destroy a restored document.
	meta, err := metadata.LoadTolerant(folder)
	if err != nil {
		h.logAction(r, "WARNING: restoring %s with unreadable metadata (%v) — deletedAt marker not cleared; purge falls back to folder mtime", id, err)
	} else if meta != nil {
		meta.DeletedAt = nil
		meta.ApplyUpdated(actorFromRequest(r))
		if err := meta.Save(folder); err != nil {
			h.logAction(r, "WARNING: restored %s but failed to clear the deletedAt marker: %v", id, err)
		}
	}
	if _, err := h.Library.RestoreFromTrash(id); err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	h.logAction(r, "document restored from trash: %s", id)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "restored": true})
}

// permanentDeleteDocument permanently removes a trashed document. Admin-only;
// requires an explicit confirmation (the client confirms the 3-second cooldown
// before sending this).
func (h *Handlers) permanentDeleteDocument(w http.ResponseWriter, r *http.Request, id string) {
	if roleFromRequest(r) != "admin" {
		writeError(w, http.StatusForbidden, "permanently deleting a document requires the admin role")
		return
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := h.Library.PurgeDeleted(id); err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	h.logAction(r, "document permanently deleted: %s", id)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "permanentlyDeleted": true})
}

func (h *Handlers) listHistory(w http.ResponseWriter, r *http.Request, id string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	snaps, err := versioning.Snapshots(filepath.Join(folder, "history"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	versions := make([]map[string]any, 0, len(snaps))
	for _, ts := range snaps {
		rec, _ := versioning.ReadRecord(filepath.Join(folder, "history"), ts)
		v := map[string]any{"timestamp": ts}
		if rec != nil {
			v["author"] = rec.Author
			v["comment"] = rec.Comment
		}
		versions = append(versions, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": versions})
}

func (h *Handlers) getVersion(w http.ResponseWriter, r *http.Request, id, ts string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	content, err := versioning.ReadSnapshot(filepath.Join(folder, "history"), ts)
	if err != nil {
		writeError(w, http.StatusNotFound, "snapshot not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "timestamp": ts, "body": content})
}

func (h *Handlers) restoreVersion(w http.ResponseWriter, r *http.Request, id, ts string) {
	actor, ok := h.requireActor(w, r, auth.RoleEditor)
	if !ok {
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	json.NewDecoder(r.Body).Decode(&body) // comment optional-ish
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	if !h.lockConflict(w, id, actor) {
		return
	}
	comment := body.Comment
	if comment == "" {
		comment = "restored from " + ts
	}
	currentPath := filepath.Join(folder, "current.md")
	newTs, err := versioning.Restore(filepath.Join(folder, "history"), currentPath, ts, actor, comment)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	h.logAction(r, "document version restored: %s (from %s)", id, ts)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "version": newTs})
}

func (h *Handlers) handleAuth(w http.ResponseWriter, r *http.Request, parts []string) {
	// GET /api/auth/accounts — dev-mode account list for the user switcher.
	if len(parts) == 2 && parts[1] == "accounts" && r.Method == http.MethodGet {
		accts := make([]map[string]string, 0, len(h.Deps.Accounts))
		for _, a := range h.Deps.Accounts {
			if a.Username == "" {
				continue
			}
			accts = append(accts, map[string]string{"username": a.Username, "role": string(a.Role)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"accounts": accts})
		return
	}
	writeError(w, http.StatusNotFound, "unknown auth endpoint")
}

func (h *Handlers) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	vals := r.URL.Query()
	if msg := dateFilterError(vals); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	docs := h.filteredDocuments(vals, false)
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "documents": docs})
}

func (h *Handlers) handleAdmin(w http.ResponseWriter, r *http.Request, parts []string) {
	// The former /api/admin/locks and /api/admin/jobs stubs were removed —
	// /api/management/* is the real surface.
	writeError(w, http.StatusNotFound, "unknown admin endpoint")
}

// handleDownload serves a document as a downloadable file (spec: document export).
// ?format=md renders the markdown (a zip archive when images are present);
// ?format=html renders a self-contained HTML page (also zipped with the images
// folder when images are present); ?format=pdf renders a PDF via the rayomd
// CLI (only available when the executable is present). All are forced
// attachments (Content-Disposition: attachment) so the browser downloads
// rather than displaying them.
func (h *Handlers) handleDownload(w http.ResponseWriter, r *http.Request, id string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	content, err := h.Library.Read(id)
	if err != nil {
		writeError(w, statusForErr(err), err.Error())
		return
	}
	meta, _ := metadata.LoadTolerant(folder)
	title := ""
	if meta != nil {
		title = meta.Title
	}
	doc := export.Document{ID: id, Title: title, Body: content, Folder: folder}
	// Optional: include supplementary files in the zip (md/html only).
	doc.IncludeSupplementary = strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("includeSupplement")), "1") ||
		strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("includeSupplement")), "true")
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}
	var data []byte
	var filename, contentType string
	switch format {
	case "md", "markdown":
		data, filename, contentType, err = export.Markdown(doc)
	case "html":
		data, filename, contentType, err = export.HTML(doc)
	case "pdf":
		if !export.PDFAvailable(h.Deps.RayomdPath.String()) {
			writeError(w, http.StatusServiceUnavailable, "PDF export is unavailable: the rayomd executable was not found")
			return
		}
		data, filename, contentType, err = export.PDF(doc, h.Deps.RayomdPath.String())
	default:
		writeError(w, http.StatusBadRequest, "unsupported format (use md, html or pdf)")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", contentDisposition(filename))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// --- helpers ---

// resolveDocFolder locates a document's folder. When `deleted` is true the
// document is looked up in the trash; otherwise in the live library.
func (h *Handlers) resolveDocFolder(id string, deleted bool) (string, error) {
	if deleted {
		return library.ResolveTrashExisting(h.Library.Root, id)
	}
	return library.ResolveExisting(h.Library.Root, id)
}

// metaFor loads the metadata sidecar for a live document.
func (h *Handlers) metaFor(id string) (*metadata.Meta, error) {
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		return nil, err
	}
	return metadata.Load(folder, h.Meta.PreApprovedTags, h.Meta.TagsPolicy)
}

// handleTemp handles /api/documents/{id}/temp[/download]
// tempSizeCap returns the maximum temp-scratch size (bytes) for a document:
// the committed document's size plus 10 MiB of headroom, hard-capped at
// 25 MiB. If the committed size cannot be determined, the hard cap applies.
func tempSizeCap(root, id string) int64 {
	const headroom = 10 << 20
	const hardCap = 25 << 20
	if folder, err := library.ResolveExisting(root, id); err == nil {
		if fi, err := os.Stat(filepath.Join(folder, "current.md")); err == nil {
			if c := fi.Size() + headroom; c < hardCap {
				return c
			}
		}
	}
	return hardCap
}

func (h *Handlers) handleTemp(w http.ResponseWriter, r *http.Request, id string, parts []string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch r.Method {
	case http.MethodPut, http.MethodPost:
		actor, ok := h.requireActor(w, r, auth.RoleEditor)
		if !ok {
			return
		}
		if !h.lockConflict(w, id, actor) {
			return
		}
		var content string
		// A genuinely empty body is tolerated (nothing sent yet); malformed
		// JSON must NOT be silently treated as empty content — that would
		// wipe the scratch file on a truncated request.
		if err := decodeTempBody(r, &content); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		// Temp scratch is bounded by the document's committed size plus head-
		// room for in-progress edits: current.md size + 10 MiB, hard cap 25 MiB.
		if cap := tempSizeCap(h.Library.Root, id); int64(len(content)) > cap {
			writeError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("temp content exceeds the %d byte limit for this document", cap))
			return
		}
		name, err := library.WriteTemp(h.Library.Root, id, content, actor)
		if err != nil {
			writeError(w, statusForErr(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"temp": name})
	case http.MethodDelete:
		actor, ok := h.requireActor(w, r, auth.RoleEditor)
		if !ok {
			return
		}
		if !h.lockConflict(w, id, actor) {
			return
		}
		if err := library.PurgeTemp(h.Library.Root, id); err != nil {
			writeError(w, statusForErr(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"purged": true})
	case http.MethodGet:
		if len(parts) >= 4 && parts[3] == "download" {
			content, err := library.ReadTemp(h.Library.Root, id)
			if err != nil {
				writeError(w, statusForErr(err), err.Error())
				return
			}
			w.Header().Set("Content-Type", "text/markdown")
			w.Header().Set("Content-Disposition", contentDisposition("temp-"+id+".md"))
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(content))
			return
		}
		// default: return scratch content
		content, err := library.ReadTemp(h.Library.Root, id)
		if err != nil {
			writeError(w, statusForErr(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"content": content})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// decodeTempBody decodes a temp-scratch PUT/POST body. A truly empty body
// (nothing sent) is tolerated and leaves content empty; any non-empty body
// must be valid JSON — a truncated request must never be mistaken for
// "clear the scratch".
func decodeTempBody(r *http.Request, content *string) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxTempBodyRead))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return err
	}
	*content = body.Content
	return nil
}

// maxTempBodyRead bounds the raw temp body read; anything larger is
// rejected by the size-cap check downstream. The hard cap is 25 MiB plus
// JSON escaping headroom.
const maxTempBodyRead = 32 << 20

// contentDisposition builds an attachment Content-Disposition header per
// RFC 6266/5987: an ASCII fallback filename plus a UTF-8 encoded filename*
// so non-ASCII names (e.g. CJK titles) survive the browser download.
func contentDisposition(filename string) string {
	ascii := make([]rune, 0, len(filename))
	for _, r := range filename {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			ascii = append(ascii, r)
		} else {
			ascii = append(ascii, '_')
		}
	}
	fallback := strings.Trim(string(ascii), "._")
	if fallback == "" {
		fallback = "download"
	}
	// Avoid a leading dot (hidden file in some shells).
	fallback = strings.TrimLeft(fallback, ".")
	if fallback == "" {
		fallback = "download"
	}
	encoded := url.PathEscape(filename)
	encoded = strings.ReplaceAll(encoded, "!", "%21")
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", fallback, encoded)
}
