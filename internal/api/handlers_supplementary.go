// handlers_supplementary.go implements the supplementary-file endpoints
// (list, upload, serve) for files stored in a document's supplementary/ folder.
package api

import (
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/supplementary"
)

// handleSupplementary serves /api/documents/{id}/supplementary[/{file}]
func (h *Handlers) handleSupplementary(w http.ResponseWriter, r *http.Request, id string, parts []string) {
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
	supDir := filepath.Join(folder, "supplementary")
	switch r.Method {
	case http.MethodPost:
		if _, ok := h.requireActor(w, r, auth.RoleEditor); !ok {
			return
		}
		maxBytes := int64(supplementary.DefaultMaxBytes)
		if h.Deps.MaxSupplementaryBytes != nil {
			if v := h.Deps.MaxSupplementaryBytes.Load(); v > 0 {
				maxBytes = v
			}
		}
		// ParseMultipartForm must be able to hold at most maxBytes + 1 MiB of
		// overhead.
		if err := r.ParseMultipartForm(maxBytes + 1024*1024); err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart body: "+err.Error())
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "missing file (field 'file')")
			return
		}
		defer file.Close()
		name, size, err := supplementary.Upload(supDir, file, header.Filename, int(maxBytes))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		h.logAction(r, "supplementary file uploaded: %s (%s)", id, name)
		writeJSON(w, http.StatusCreated, map[string]any{
			"name":         name,
			"sizeBytes":    size,
			"originalName": header.Filename,
		})
	case http.MethodGet:
		if len(parts) == 3 {
			info, err := supplementary.List(supDir)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"files": info})
			return
		}
		if len(parts) == 4 {
			name := parts[3]
			raw, err := supplementary.ReadFile(supDir, name)
			if err != nil {
				writeError(w, statusForErr(err), err.Error())
				return
			}
			w.Header().Set("Content-Type", contentType(filepath.Join(supDir, name)))
			w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			w.Write(raw)
			return
		}
		writeError(w, http.StatusNotFound, "unknown supplementary endpoint")
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// countSupplementary returns the number of supplementary files present (used
// by the export handler to decide whether to offer inclusion).
func (h *Handlers) countSupplementary(folder string) int {
	info, err := supplementary.List(filepath.Join(folder, "supplementary"))
	if err != nil {
		return 0
	}
	return len(info)
}

// listSupplementaryFiles returns the stored supplementary names.
func listSupplementaryFiles(folder string) []string {
	info, err := supplementary.List(filepath.Join(folder, "supplementary"))
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(info))
	for _, f := range info {
		out = append(out, f.Name)
	}
	return out
}
