// Package images handles upload, validation, and cleanup of document images
// (spec §2.7, §5.3).
package images

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxUploadBytes is the size cap for a single uploaded image (20 MiB).
const MaxUploadBytes = 20 * 1024 * 1024

// Sidecar is the required metadata stored next to each image (spec §5.3).
type Sidecar struct {
	OriginalName string    `json:"originalName"`
	SizeBytes    int64     `json:"sizeBytes"`
	MimeType     string    `json:"mimeType"`
	Description  string    `json:"description"`
	UploadedBy   string    `json:"uploadedBy"`
	UploadedAt   time.Time `json:"uploadedAt"`
}

// ExtensionForMIME returns the canonical filename extension for a detected
// MIME type (e.g. ".jpg" for image/jpeg).
func ExtensionForMIME(mimeType string) string {
	return allowedMimes[mimeType]
}

var allowedMimes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Upload stores the image at imagesDir with a unique image ID.
// Description is required (spec §2.7). Returns the image ID.
func Upload(imagesDir string, r io.Reader, originalName, description, uploadedBy string) (string, *Sidecar, error) {
	if strings.TrimSpace(description) == "" {
		return "", nil, fmt.Errorf("image description required (spec §2.7)")
	}
	body, err := io.ReadAll(io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return "", nil, fmt.Errorf("read upload: %w", err)
	}
	if len(body) > MaxUploadBytes {
		return "", nil, fmt.Errorf("image exceeds the %d byte upload limit", MaxUploadBytes)
	}
	// Content sniffing is the only source of truth for the mime type.
	detected := http.DetectContentType(body)
	if _, ok := allowedMimes[detected]; !ok {
		return "", nil, fmt.Errorf("unsupported image type %q (allowed: png, jpeg, gif, webp)", detected)
	}
	ext := allowedMimes[detected]

	if err := os.MkdirAll(imagesDir, 0o755); err != nil {
		return "", nil, err
	}
	// UnixNano can collide between fast successive uploads; keep drawing
	// candidate IDs until one is free.
	var imageID, filename, path string
	for {
		imageID = fmt.Sprintf("img-%d", time.Now().UnixNano())
		filename = imageID + ext
		path = filepath.Join(imagesDir, filename)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return "", nil, fmt.Errorf("write image: %w", err)
	}
	sidecar := &Sidecar{
		OriginalName: originalName,
		SizeBytes:    int64(len(body)),
		MimeType:     detected,
		Description:  strings.TrimSpace(description),
		UploadedBy:   uploadedBy,
		UploadedAt:   time.Now().UTC(),
	}
	data, _ := json.MarshalIndent(sidecar, "", "  ")
	sidecarPath := filepath.Join(imagesDir, imageID+".json")
	if err := os.WriteFile(sidecarPath, data, 0o644); err != nil {
		return "", nil, fmt.Errorf("write sidecar: %w", err)
	}
	return imageID, sidecar, nil
}

// ImageRefs extracts every image relative reference from a markdown body
// (spec §5.3). Returns the set of image IDs referenced.
func ImageRefs(body string) map[string]bool {
	refs := map[string]bool{}
	mdRe := regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)`)
	for _, m := range mdRe.FindAllStringSubmatch(body, -1) {
		path := strings.TrimSpace(m[1])
		if id := refID(path); id != "" {
			refs[id] = true
		}
	}
	rawRe := regexp.MustCompile(`images/([A-Za-z0-9_-]+)\.(png|jpe?g|gif|webp)`)
	for _, m := range rawRe.FindAllStringSubmatch(body, -1) {
		refs[m[1]] = true
	}
	return refs
}

func refID(path string) string {
	base := filepath.Base(path)
	dot := strings.LastIndex(base, ".")
	if dot < 0 {
		return ""
	}
	return strings.TrimSuffix(base, base[dot:])
}

// Cleanup deletes images no longer referenced by ANY of the given markdown
// bodies (the current body plus every historical version) — an image is only
// deleted when no markdown version references it (spec §2.7, §5.3).
// Returns the list of deleted image IDs.
func Cleanup(imagesDir string, bodies []string) ([]string, error) {
	entries, err := os.ReadDir(imagesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	refs := map[string]bool{}
	for _, b := range bodies {
		for id := range ImageRefs(b) {
			refs[id] = true
		}
	}
	var deleted []string
	imageIDs := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, filepath.Ext(name))
		imageIDs[id] = true
	}
	for id := range imageIDs {
		if refs[id] {
			continue
		}
		for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp"} {
			os.Remove(filepath.Join(imagesDir, id+ext))
		}
		os.Remove(filepath.Join(imagesDir, id+".json"))
		deleted = append(deleted, id)
	}
	return deleted, nil
}

// ReadSidecar reads an image sidecar. Returns nil if absent.
func ReadSidecar(imagesDir, imageID string) (*Sidecar, error) {
	data, err := os.ReadFile(filepath.Join(imagesDir, imageID+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var s Sidecar
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
