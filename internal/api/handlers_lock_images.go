// handlers_lock_images.go implements locking and image endpoints (spec §8).
package api

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/auth"

	"github.com/mark-it-down/mark-it-down/internal/images"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

// handleLock handles /api/documents/{id}/lock[/{action}]
func (h *Handlers) handleLock(w http.ResponseWriter, r *http.Request, id string, parts []string) {
	action := "acquire"
	if len(parts) >= 4 {
		switch parts[3] {
		case "unlock":
			action = "release"
		case "force_unlock":
			action = "force"
		case "confirm":
			action = "confirm"
		}
	}
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	m := lockManager(h)
	actor := actorFromRequest(r) // auth middleware injects; "api" in skeleton phases

	switch action {
	case "acquire":
		if roleFromRequest(r) == auth.RoleViewer {
			writeError(w, http.StatusForbidden, "viewers cannot check out documents")
			return
		}
		lock, err := m.Acquire(id, actor)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		meta, _ := h.metaFor(id)
		if meta == nil {
			meta = metadata.New(id, "", actor)
		}
		meta.LockedBy = lock.LockedBy
		lockAt := lock.LockedAt
		meta.LockedAt = &lockAt
		expiries := lock.LockExpiresAt
		meta.LockExpiresAt = &expiries
		meta.ApplyUpdated(actor)
		meta.Save(folder)
		h.logAction(r, "checkout acquired: %s (expires %s)", id, lock.LockExpiresAt.Format(time.RFC3339))
		writeJSON(w, http.StatusOK, map[string]any{"lockedBy": lock.LockedBy, "expiresAt": lock.LockExpiresAt})
	case "release":
		released, err := m.Release(id, actor)
		if err != nil {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		if released == nil {
			writeJSON(w, http.StatusOK, map[string]any{"released": false})
			return
		}
		meta, _ := h.metaFor(id)
		if meta != nil {
			meta.LockedBy = ""
			meta.LockedAt = nil
			meta.LockExpiresAt = nil
			meta.ApplyUpdated(actor)
			meta.Save(folder)
		}
		h.logAction(r, "checkout released: %s (was held by %s)", id, released.LockedBy)
		writeJSON(w, http.StatusOK, map[string]any{"released": true, "lockedBy": released.LockedBy})
	case "force":
		if roleFromRequest(r) != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "force unlock requires the admin role")
			return
		}
		released, err := m.ForceRelease(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// temp file is NOT deleted (spec §2.5)
		meta, _ := h.metaFor(id)
		if meta != nil {
			meta.LockedBy = ""
			meta.LockedAt = nil
			meta.LockExpiresAt = nil
			meta.ApplyUpdated(actor)
			meta.Save(folder)
		}
		h.logAction(r, "checkout force-unlocked (admin): %s", id)
		writeJSON(w, http.StatusOK, map[string]any{"released": released != nil, "forced": true})
	case "confirm":
		lock, err := m.Confirm(id, actor)
		if err != nil {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"expiresAt": lock.LockExpiresAt})
	}
}

var imgIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// handleImages handles /api/documents/{id}/images[/{imageId}]
func (h *Handlers) handleImages(w http.ResponseWriter, r *http.Request, id string, parts []string) {
	id, err := library.DocumentID(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := library.ResolveExisting(h.Library.Root, id)
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	imagesDir := filepath.Join(folder, "images")
	switch r.Method {
	case http.MethodPost:
		if _, ok := h.requireActor(w, r, auth.RoleEditor); !ok {
			return
		}
		if err := r.ParseMultipartForm(20 * 1024 * 1024); err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
			return
		}
		file, header, err := r.FormFile("image")
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "missing image file (field 'image')")
			return
		}
		defer file.Close()
		description := r.FormValue("description")
		imageID, sidecar, err := images.Upload(imagesDir, file, header.Filename, description, actorFromRequest(r))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"imageId": imageID, "ext": images.ExtensionForMIME(sidecar.MimeType), "sidecar": sidecar})
	case http.MethodGet:
		if len(parts) == 3 {
			entries, err := os.ReadDir(imagesDir)
			if err != nil {
				if os.IsNotExist(err) {
					writeJSON(w, http.StatusOK, map[string]any{"images": []any{}})
					return
				}
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			imageList := []map[string]any{}
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
					continue
				}
				imageID := strings.TrimSuffix(e.Name(), ".json")
				sidecar, _ := images.ReadSidecar(imagesDir, imageID)
				if sidecar != nil {
					imageList = append(imageList, map[string]any{
						"imageId":      imageID,
						"originalName": sidecar.OriginalName,
						"description":  sidecar.Description,
						"sizeBytes":    sidecar.SizeBytes,
						"mimeType":     sidecar.MimeType,
					})
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"images": imageList})
			return
		}
		if len(parts) == 4 {
			imageID := parts[3]
			if imgIDRe.MatchString(imageID) {
				// valid
			} else {
				writeError(w, http.StatusBadRequest, "invalid image id")
				return
			}
			for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp"} {
				p := filepath.Join(imagesDir, imageID+ext)
				if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
					data, err := os.ReadFile(p)
					if err != nil {
						writeError(w, http.StatusInternalServerError, "read image failed")
						return
					}
					w.Header().Set("Content-Type", contentType(p))
					w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					w.WriteHeader(http.StatusOK)
					w.Write(data)
					return
				}
			}
			writeError(w, http.StatusNotFound, "image not found")
			return
		}
		writeError(w, http.StatusNotFound, "unknown image endpoint")
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
