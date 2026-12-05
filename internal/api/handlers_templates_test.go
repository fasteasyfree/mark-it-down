package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/library"
)

func newTemplateServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	tplDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tplDir, "notes.md"), []byte("# Notes template\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	metaSvc := &MetaService{PreApprovedTags: []string{}, TagsPolicy: "open"}
	tplDirAtomic := &AtomicString{}
	tplDirAtomic.Set(tplDir)
	defTemplate := &AtomicString{}
	defTemplate.Set("notes.md")
	lib, err := library.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandlers(Deps{
		Library:         lib,
		Meta:            metaSvc,
		Accounts:        []auth.DevAccount{{Username: "admin.cara", Role: "admin"}},
		TemplatesDir:    tplDirAtomic,
		DefaultTemplate: defTemplate,
	})
	mux := http.NewServeMux()
	mux.Handle("/api/", auth.DevMiddleware([]auth.DevAccount{
		{Username: "admin.cara", Role: "admin"},
	}, http.HandlerFunc(h.Handle)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, tplDir
}

func getTemplates(t *testing.T, url string) map[string]any {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func TestTemplatesEndpoint(t *testing.T) {
	srv, _ := newTemplateServer(t)
	out := getTemplates(t, srv.URL+"/api/templates")
	if out["defaultTemplate"] != "notes.md" {
		t.Errorf("defaultTemplate = %v", out["defaultTemplate"])
	}
	tmpls, ok := out["templates"].([]any)
	if !ok || len(tmpls) != 1 {
		t.Fatalf("templates = %v", out["templates"])
	}
	item := tmpls[0].(map[string]any)
	if item["name"] != "notes.md" || item["label"] != "notes" {
		t.Errorf("item = %v", item)
	}
}

func TestCreateDocumentWithTemplate(t *testing.T) {
	srv, _ := newTemplateServer(t)
	body := `{"id":"tmpl-doc","title":"From Template","template":"notes.md"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := os.ReadFile("/dev/null")
		_ = b
		t.Fatalf("status = %d", resp.StatusCode)
	}
	// fetch the created doc and verify its body
	req2, _ := http.NewRequest("GET", srv.URL+"/api/documents/tmpl-doc", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var doc map[string]any
	json.NewDecoder(resp2.Body).Decode(&doc)
	if doc["body"] != "# Notes template\n" {
		t.Errorf("body = %q", doc["body"])
	}
}

func TestCreateDocumentBadTemplate(t *testing.T) {
	srv, _ := newTemplateServer(t)
	body := `{"id":"bad-tmpl","title":"Bad","template":"../escape.md"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestCreateDocumentStoresDescriptionAndPrefix(t *testing.T) {
	srv, tplDir := newTemplateServer(t)
	if err := os.WriteFile(filepath.Join(tplDir, "notes.md.meta.json"), []byte(`{"prefix":"System Process"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"desc-doc","title":"Desc","template":"notes.md","description":"new user onboarding"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var created map[string]any
	json.NewDecoder(resp.Body).Decode(&created)
	if created["description"] != "new user onboarding" {
		t.Errorf("description = %v", created["description"])
	}
	if created["templatePrefix"] != "System Process" {
		t.Errorf("templatePrefix = %v", created["templatePrefix"])
	}

	// fetch back and verify the metadata carries both
	req2, _ := http.NewRequest("GET", srv.URL+"/api/documents/desc-doc", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var doc map[string]any
	json.NewDecoder(resp2.Body).Decode(&doc)
	if doc["description"] != "new user onboarding" {
		t.Errorf("doc description = %v", doc["description"])
	}
	if doc["templatePrefix"] != "System Process" {
		t.Errorf("doc templatePrefix = %v", doc["templatePrefix"])
	}
}

func TestPatchMetaUpdatesDescription(t *testing.T) {
	srv, _ := newTemplateServer(t)
	// create first
	body := `{"id":"meta-desc-doc","title":"Meta Desc","description":"original"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// patch the description
	req, _ = http.NewRequest("PATCH", srv.URL+"/api/documents/meta-desc-doc", strings.NewReader(`{"description":"revised synopsis"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if out["description"] != "revised synopsis" {
		t.Errorf("description = %v", out["description"])
	}

	// and clearing it works
	req, _ = http.NewRequest("PATCH", srv.URL+"/api/documents/meta-desc-doc", strings.NewReader(`{"description":""}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out2 map[string]any
	json.NewDecoder(resp.Body).Decode(&out2)
	if out2["description"] != "" {
		t.Errorf("after clear: description = %v", out2["description"])
	}
}

func TestCreateDocumentStoresTemplateID(t *testing.T) {
	srv, tplDir := newTemplateServer(t)
	// give the template a coloured sidecar
	sidecar := `{"prefix":"Notes","color":"#bbf7d0"}`
	if err := os.WriteFile(filepath.Join(tplDir, "notes.md.meta.json"), []byte(sidecar), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"tid-doc","title":"ID Check","template":"notes.md"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	// the list payload carries templateId and the resolved templateColor
	req2, _ := http.NewRequest("GET", srv.URL+"/api/documents", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var list struct {
		Documents []map[string]any `json:"documents"`
	}
	json.NewDecoder(resp2.Body).Decode(&list)
	var found map[string]any
	for _, d := range list.Documents {
		if d["id"] == "tid-doc" {
			found = d
		}
	}
	if found == nil {
		t.Fatal("document not in list")
	}
	if found["templateId"] != "notes.md" {
		t.Errorf("templateId = %v", found["templateId"])
	}
	if found["templateColor"] != "#bbf7d0" {
		t.Errorf("templateColor = %v", found["templateColor"])
	}
	// and the single-document payload carries both as well
	req3, _ := http.NewRequest("GET", srv.URL+"/api/documents/tid-doc", nil)
	req3.Header.Set(auth.DevUserHeader, "admin.cara")
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	var doc map[string]any
	json.NewDecoder(resp3.Body).Decode(&doc)
	if doc["templateId"] != "notes.md" {
		t.Errorf("get templateId = %v", doc["templateId"])
	}
	if doc["templateColor"] != "#bbf7d0" {
		t.Errorf("get templateColor = %v", doc["templateColor"])
	}
}

func TestCreateDocumentNoTemplateHasNoTemplateFields(t *testing.T) {
	srv, _ := newTemplateServer(t)
	body := `{"id":"plain-doc","title":"Plain"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/documents", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req2, _ := http.NewRequest("GET", srv.URL+"/api/documents", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var list struct {
		Documents []map[string]any `json:"documents"`
	}
	json.NewDecoder(resp2.Body).Decode(&list)
	for _, d := range list.Documents {
		if d["id"] == "plain-doc" {
			if _, ok := d["templateId"]; ok {
				t.Errorf("templateId should be absent: %v", d["templateId"])
			}
			if _, ok := d["templateColor"]; ok {
				t.Errorf("templateColor should be absent: %v", d["templateColor"])
			}
			return
		}
	}
	t.Fatal("document not in list")
}

func TestTemplatesListIncludesDisplayName(t *testing.T) {
	srv, tplDir := newTemplateServer(t)
	if err := os.WriteFile(filepath.Join(tplDir, "notes.md.meta.json"), []byte(`{"name":"Meeting Notes"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := getTemplates(t, srv.URL+"/api/templates")
	tpls, _ := out["templates"].([]any)
	if len(tpls) != 1 {
		t.Fatalf("templates = %v", out["templates"])
	}
	tpl, _ := tpls[0].(map[string]any)
	if tpl["displayName"] != "Meeting Notes" {
		t.Errorf("displayName = %v", tpl["displayName"])
	}
}
