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
	h := NewHandlers(Deps{
		Library: lib, Meta: metaSvc, LockMgr: lm, Accounts: accounts,
		Mgmt: &MgmtDeps{
			Runner:     runner,
			Live:       live,
			LockMgr:    lm,
			ConfigPath: cfgPath,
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
