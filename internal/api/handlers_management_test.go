package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/jobs"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
)

// testManagementServer builds a test server with a real runner and config
// file. Returns the server, the config path, and the runner.
func testManagementServer(t *testing.T) (*httptest.Server, string, *jobs.Runner, *jobs.Live, *library.Library) {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "library"), 0o755)
	lib, err := library.New(filepath.Join(dir, "library"))
	if err != nil {
		t.Fatal(err)
	}

	// write a minimal valid config file
	cfgPath := filepath.Join(dir, "config.json")
	cfgJSON := fmt.Sprintf(`{
  "libraryFolder": %q,
  "cacheDb": %q,
  "webRoot": %q,
  "listenAddr": "127.0.0.1:8080",
  "authMode": "dev",
  "devTestAccounts": [{"username":"admin.cara","role":"admin"},{"username":"editor.alice","role":"editor"},{"username":"viewer.bob","role":"viewer"}],
  "lockTTLSeconds": 1800,
  "lockConfirmTimeoutSeconds": 300,
  "maxVersionsPerDocument": 20,
  "tempFileMaxAgeSeconds": 86400,
  "tags": {"policy":"open"},
  "jobIntervalsSeconds": {"scanner":300,"lockReaper":60,"tempSweeper":600,"linkCleanup":3600,"reconciler":300,"cacheRebuilder":0,"logPurging":86400},
  "logLevel": "info",
  "logRetentionDays": 14,
  "importFolder": "import",
  "importScanIntervalSeconds": 60
}`, lib.Root, filepath.Join(dir, "cache.db"), dir)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	live := jobs.NewLive(map[string]time.Duration{
		"scanner": 300 * time.Second, "lockReaper": 60 * time.Second, "tempSweeper": 600 * time.Second,
		"linkCleanup": 3600 * time.Second, "reconciler": 300 * time.Second, "cacheRebuilder": 0,
		"logPurging": 86400 * time.Second, "importer": 60 * time.Second,
	}, 86400*time.Second, 14, 30, "import")

	runner := jobs.NewRunner()
	runner.Add(&jobs.Scanner{Library: lib, Live: live})
	runner.Start()

	lm := locks.New(30*time.Minute, 5*time.Minute)
	metaSvc := &MetaService{PreApprovedTags: []string{}, TagsPolicy: "open"}
	accounts := []auth.DevAccount{
		{Username: "admin.cara", Role: "admin"},
		{Username: "editor.alice", Role: "editor"},
		{Username: "viewer.bob", Role: "viewer"},
	}
	templatesDir := filepath.Join(dir, "templates")
	if err := os.MkdirAll(templatesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templatesDir, "notes.md"), []byte("# Notes\n\nDraft template content.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tDir := new(AtomicString)
	tDir.Set(templatesDir)

	h := NewHandlers(Deps{
		Library: lib, Meta: metaSvc, LockMgr: lm, Accounts: accounts,
		TemplatesDir: tDir,
		Mgmt: &MgmtDeps{
			Runner:       runner,
			Live:         live,
			LockMgr:      lm,
			ConfigPath:   cfgPath,
			TemplatesDir: tDir,
		},
	})
	mux := http.NewServeMux()
	mux.Handle("/api/", auth.DevMiddleware(accounts, http.HandlerFunc(h.Handle)))
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		runner.Stop()
		srv.Close()
	})
	return srv, cfgPath, runner, live, lib
}

func TestMgmtJobsRequiresAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	for _, user := range []string{"viewer.bob", "editor.alice"} {
		req, _ := http.NewRequest("GET", srv.URL+"/api/management/jobs", nil)
		req.Header.Set(auth.DevUserHeader, user)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("user %s: status = %d, want 403", user, resp.StatusCode)
		}
	}
}

func TestMgmtJobsAsAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/jobs", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out struct {
		Jobs []jobs.JobStatus `json:"jobs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Jobs) != 1 || out.Jobs[0].Name != "scanner" {
		t.Fatalf("jobs = %v", out.Jobs)
	}
}

func TestMgmtConfigRequiresAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/config", nil)
	req.Header.Set(auth.DevUserHeader, "viewer.bob")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestMgmtConfigPostWritesFileAndAppliesLive(t *testing.T) {
	srv, cfgPath, runner, live, _ := testManagementServer(t)

	body := `{"lockTTLSeconds": 600, "logLevel": "warn", "jobIntervalsSeconds": {"scanner": 42}}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/config", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	// config file updated
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"lockTTLSeconds": 600`) {
		t.Fatalf("config file not updated: %s", data)
	}
	if !strings.Contains(string(data), `"logLevel": "warn"`) {
		t.Fatalf("config file not updated: %s", data)
	}
	if !strings.Contains(string(data), `"scanner": 42`) {
		t.Fatalf("config file not updated: %s", data)
	}

	// live values applied: the interval change reaches the Live object
	if got := live.GetInterval("scanner"); got != 42*time.Second {
		t.Fatalf("live scanner interval = %v, want 42s", got)
	}
	_ = runner
}

func TestMgmtConfigPostRejectsNonEditable(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/config", strings.NewReader(`{"listenAddr":"0.0.0.0:9999"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestMgmtConfigPostRejectsInvalid(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/config", strings.NewReader(`{"logLevel":"bogus"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", resp.StatusCode)
	}
}

func TestMgmtConfigGetSnapshotShape(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/config", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Config map[string]any `json:"config"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Config["lockTTLSeconds"] == nil {
		t.Fatal("snapshot missing lockTTLSeconds")
	}
	if _, ok := out.Config["listenAddr"]; ok {
		t.Fatal("snapshot must not include non-editable listenAddr")
	}
	if _, ok := out.Config["jobIntervalsSeconds"]; !ok {
		t.Fatal("snapshot missing jobIntervalsSeconds")
	}
}

func TestMgmtManualRunRequiresAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/jobs/scanner/run", nil)
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestMgmtManualRunAsAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/jobs/scanner/run", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	// unknown job → 404
	req2, _ := http.NewRequest("POST", srv.URL+"/api/management/jobs/nope/run", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp2.StatusCode)
	}
}

func TestMgmtTemplatesList(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/templates", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var out struct {
		Templates []map[string]any `json:"templates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Templates) != 1 || out.Templates[0]["name"] != "notes.md" {
		t.Fatalf("templates = %v", out.Templates)
	}
}

func TestMgmtTemplateGetRequiresAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	for _, user := range []string{"viewer.bob", "editor.alice"} {
		req, _ := http.NewRequest("GET", srv.URL+"/api/management/templates/notes.md", nil)
		req.Header.Set(auth.DevUserHeader, user)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("user %s: status = %d, want 403", user, resp.StatusCode)
		}
	}
}

func TestMgmtTemplateGetAndSave(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)

	// read
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/templates/notes.md", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get: status = %d", resp.StatusCode)
	}
	var out struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if out.Content != "# Notes\n\nDraft template content.\n" {
		t.Fatalf("content = %q", out.Content)
	}

	// save
	req, _ = http.NewRequest("PUT", srv.URL+"/api/management/templates/notes.md", strings.NewReader(`{"content":"# Notes\n\nEdited.\n"}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save: status = %d", resp.StatusCode)
	}

	// verify the file on disk
	// (locate it via the same Resolve path used by the handler)
	// The test server reuses the handler's TemplatesDir; read back via GET.
	req, _ = http.NewRequest("GET", srv.URL+"/api/management/templates/notes.md", nil)
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out2 struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&out2); err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if out2.Content != "# Notes\n\nEdited.\n" {
		t.Fatalf("after save: content = %q", out2.Content)
	}
}

func TestMgmtTemplateSaveRejectsEmptyAndUnknown(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	// empty content — 422
	req, _ := http.NewRequest("PUT", srv.URL+"/api/management/templates/notes.md", strings.NewReader(`{"content":"  \n "}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("empty save: status = %d, want 422", resp.StatusCode)
	}

	// unknown template — 404
	req, _ = http.NewRequest("PUT", srv.URL+"/api/management/templates/missing.md", strings.NewReader(`{"content":"# x\n"}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown save: status = %d, want 404", resp.StatusCode)
	}
}

func TestMgmtTemplatesRequiresAdminList(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/api/management/templates", nil)
	req.Header.Set(auth.DevUserHeader, "viewer.bob")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer: status = %d, want 403", resp.StatusCode)
	}
}

func TestMgmtTemplatesCreate(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)

	// create without an explicit name → auto-named
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(`{"content":"# New one\n\nBody.\n"}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	var out struct {
		Name    string `json:"name"`
		Created bool   `json:"created"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "untitled-1.md" || !out.Created {
		t.Fatalf("out = %+v", out)
	}

	// empty content → 422
	req, _ = http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(`{"content":"  "}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("empty: status = %d, want 422", resp.StatusCode)
	}

	// explicit existing name → 422
	req, _ = http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(`{"name":"notes.md","content":"# x\n"}`))
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("existing name: status = %d, want 422", resp.StatusCode)
	}

	// viewer → 403
	req, _ = http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(`{"content":"# x\n"}`))
	req.Header.Set(auth.DevUserHeader, "viewer.bob")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer: status = %d, want 403", resp.StatusCode)
	}
}

func TestMgmtTemplatesCreateWithMeta(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	body := `{"content":"# Playbook\n\nBody.\n","name":"on-call.md","prefix":"On-Call","color":"#f8c8dc"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(body))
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
	// the template is listed with its sidecar metadata (prefix + colour)
	req2, _ := http.NewRequest("GET", srv.URL+"/api/management/templates", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var list struct {
		Templates []map[string]any `json:"templates"`
	}
	json.NewDecoder(resp2.Body).Decode(&list)
	var found map[string]any
	for _, tpl := range list.Templates {
		if tpl["name"] == "on-call.md" {
			found = tpl
		}
	}
	if found == nil {
		t.Fatal("created template not listed")
	}
	if found["prefix"] != "On-Call" {
		t.Errorf("prefix = %v", found["prefix"])
	}
	if found["color"] != "#f8c8dc" {
		t.Errorf("color = %v", found["color"])
	}
	// invalid colour is rejected
	req3, _ := http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(`{"content":"# x\n","name":"bad.md","color":"rainbow"}`))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set(auth.DevUserHeader, "admin.cara")
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("bad colour status = %d", resp3.StatusCode)
	}
}

func TestMgmtTemplatesDelete(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	// create one with metadata, then delete it
	body := `{"content":"# Temp\n\nBody.\n","name":"temp.md","displayName":"Temporary Template","color":"#bbf7d0"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/management/templates", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.DevUserHeader, "admin.cara")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", resp.StatusCode)
	}

	// DELETE the template
	req2, _ := http.NewRequest("DELETE", srv.URL+"/api/management/templates/temp.md", nil)
	req2.Header.Set(auth.DevUserHeader, "admin.cara")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", resp2.StatusCode)
	}
	// gone from the list
	req3, _ := http.NewRequest("GET", srv.URL+"/api/management/templates", nil)
	req3.Header.Set(auth.DevUserHeader, "admin.cara")
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	var list struct {
		Templates []map[string]any `json:"templates"`
	}
	json.NewDecoder(resp3.Body).Decode(&list)
	for _, tpl := range list.Templates {
		if tpl["name"] == "temp.md" {
			t.Fatal("deleted template still listed")
		}
	}
	// deleting again → 404
	req4, _ := http.NewRequest("DELETE", srv.URL+"/api/management/templates/temp.md", nil)
	req4.Header.Set(auth.DevUserHeader, "admin.cara")
	resp4, err := http.DefaultClient.Do(req4)
	if err != nil {
		t.Fatal(err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusNotFound {
		t.Errorf("second delete status = %d", resp4.StatusCode)
	}
}

func TestMgmtTemplatesDeleteRequiresAdmin(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	req, _ := http.NewRequest("DELETE", srv.URL+"/api/management/templates/notes.md", nil)
	req.Header.Set(auth.DevUserHeader, "editor.alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

// jobDescriptions is editable: object of string→string, validated and
// persisted; bad shapes are rejected.
func TestMgmtConfigPostJobDescriptions(t *testing.T) {
	srv, cfgPath, _, _, _ := testManagementServer(t)
	post := func(body string) int {
		req, _ := http.NewRequest("POST", srv.URL+"/api/management/config", strings.NewReader(body))
		req.Header.Set(auth.DevUserHeader, "admin.cara")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(`{"jobDescriptions":{"scanner":"Scans the library"}}`); code != http.StatusOK {
		t.Fatalf("valid jobDescriptions: status = %d", code)
	}
	// persisted in the config file
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Scans the library") {
		t.Fatalf("jobDescriptions not persisted: %s", raw)
	}
	if code := post(`{"jobDescriptions":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("non-object jobDescriptions: status = %d", code)
	}
	if code := post(`{"jobDescriptions":{"scanner":5}}`); code != http.StatusBadRequest {
		t.Fatalf("non-string value: status = %d", code)
	}
	if code := post(`{"bogusKey":1}`); code != http.StatusBadRequest {
		t.Fatalf("unknown key: status = %d", code)
	}
}

// PUT template replaces the whole sidecar from displayName/prefix/color;
// omitted fields clear; invalid colour is 422.
func TestMgmtTemplatePutReplacesSidecar(t *testing.T) {
	srv, _, _, _, _ := testManagementServer(t)
	do := func(method, body string) (*http.Response, int) {
		var req *http.Request
		if body == "" {
			req, _ = http.NewRequest(method, srv.URL+"/api/management/templates/notes.md", nil)
		} else {
			req, _ = http.NewRequest(method, srv.URL+"/api/management/templates/notes.md", strings.NewReader(body))
		}
		req.Header.Set(auth.DevUserHeader, "admin.cara")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp, resp.StatusCode
	}
	// PUT all three fields
	resp, code := do("PUT", `{"content":"# Notes\n\nx\n","displayName":"My Notes","prefix":"NOTE","color":"#AABBCC"}`)
	resp.Body.Close()
	if code != http.StatusOK {
		t.Fatalf("put: status = %d", code)
	}
	// GET reflects all three
	resp, code = do("GET", "")
	var out struct {
		DisplayName string `json:"displayName"`
		Prefix      string `json:"prefix"`
		Color       string `json:"color"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if out.DisplayName != "My Notes" || out.Prefix != "NOTE" || out.Color != "#aabbcc" {
		t.Fatalf("sidecar = %+v", out)
	}
	// PUT omitting color clears it (replace semantics)
	resp, code = do("PUT", `{"content":"# Notes\n\ny\n","displayName":"My Notes","prefix":"NOTE"}`)
	resp.Body.Close()
	if code != http.StatusOK {
		t.Fatalf("put2: status = %d", code)
	}
	resp, code = do("GET", "")
	out = struct {
		DisplayName string `json:"displayName"`
		Prefix      string `json:"prefix"`
		Color       string `json:"color"`
	}{}
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if out.Color != "" {
		t.Fatalf("color should be cleared, got %q", out.Color)
	}
	// invalid colour → 422
	resp, code = do("PUT", `{"content":"# Notes\n\nz\n","color":"not-a-colour"}`)
	resp.Body.Close()
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid colour: status = %d", code)
	}
}
