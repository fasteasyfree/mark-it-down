// Command server is the Mark It Down entry point.
// See technical-spec.md §1 and development-plan.md Phase 0.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/api"
	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/cache"
	"github.com/mark-it-down/mark-it-down/internal/config"
	"github.com/mark-it-down/mark-it-down/internal/jobs"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/logging"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
	"github.com/mark-it-down/mark-it-down/internal/tags"
	"sync/atomic"
)

func main() {
	configPath := flag.String("config", "conf/config.json", "path to config.json")
	flag.Parse()

	// When the default config path does not exist relative to the working
	// directory (e.g. the executable was launched from elsewhere), fall back
	// to the path relative to the executable's own directory. Only applies to
	// the default; an explicitly-passed -config path is used as-is.
	configSpecified := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configSpecified = true
		}
	})
	if !configSpecified {
		if _, err := os.Stat(*configPath); os.IsNotExist(err) {
			if exe, err := os.Executable(); err == nil {
				fallback := filepath.Join(filepath.Dir(exe), *configPath)
				if _, err := os.Stat(fallback); err == nil {
					*configPath = fallback
				}
			}
		}
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	// Dev mode safety check (spec §9)
	if cfg.AuthMode == config.AuthModeDev {
		host, _, err := net.SplitHostPort(cfg.ListenAddr)
		if err != nil {
			host = cfg.ListenAddr // no port; use the string as-is
		}
		if err := auth.EnsureDevMode(host); err != nil {
			log.Fatalf("dev mode refused: %v", err)
		}
	}

	lib, err := library.New(cfg.Resolve(cfg.LibraryFolder))
	if err != nil {
		log.Fatalf("library error: %v", err)
	}

	lockMgr := locks.New(time.Duration(cfg.LockTTLSeconds)*time.Second, time.Duration(cfg.LockConfirmTimeoutSeconds)*time.Second)

	metaSvc := &api.MetaService{
		PreApprovedTags: cfg.PreApprovedTags,
		TagsPolicy:      string(cfg.TagsPolicy()),
	}

	accounts := make([]auth.DevAccount, 0, len(cfg.DevTestAccounts))
	for _, a := range cfg.DevTestAccounts {
		accounts = append(accounts, auth.DevAccount{Username: a.Username, Role: auth.Role(a.Role)})
	}

	maxVersions := new(atomic.Int32)
	maxVersions.Store(int32(cfg.MaxVersionsPerDocument))

	// System tags + mandatory tags registry (loaded from the tags file at
	// startup; refreshed live via the management page).
	tagRegistry := tags.New()
	if err := tagRegistry.LoadSystemFile(cfg.Resolve(cfg.SystemTagsFile)); err != nil {
		log.Printf("tags: could not load system tags file: %v", err)
	}
	if err := tagRegistry.SetMandatory(cfg.MandatoryTags); err != nil {
		log.Printf("tags: invalid mandatory tags: %v", err)
	}

	// Loggers: one daily file per category (system schedules/maintenance,
	// user actions). Level comes from config (previously validated but unused).
	level, err := logging.ParseLevel(cfg.LogLevel)
	if err != nil {
		log.Fatalf("invalid logLevel: %v", err)
	}
	systemLog := logging.New(cfg.Resolve(cfg.LogDirectory), "system", level)
	actionsLog := logging.New(cfg.Resolve(cfg.LogDirectory), "actions", level)

	// Lock release hook: clear the persisted lock fields when the system
	// reaper releases an expired lock (spec §10).
	clearPersistedLock := func(id string) {
		folder, err := library.ResolveExisting(lib.Root, id)
		if err != nil {
			return
		}
		meta, err := metadata.Load(folder, cfg.PreApprovedTags, string(cfg.TagsPolicy()))
		if err != nil {
			return
		}
		if meta.LockedBy == "" {
			return
		}
		meta.LockedBy = ""
		meta.LockedAt = nil
		meta.LockExpiresAt = nil
		if err := meta.Save(folder); err != nil {
			log.Printf("lock reaper: failed to clear lock on %s: %v", id, err)
		}
	}

	// Scheduled jobs (spec §10). Intervals live in a `Live` object so the
	// management page can retune them at runtime without a restart.
	live := jobs.NewLive(map[string]time.Duration{
		"scanner":        time.Duration(cfg.JobIntervals.Scanner) * time.Second,
		"lockReaper":     time.Duration(cfg.JobIntervals.LockReaper) * time.Second,
		"tempSweeper":    time.Duration(cfg.JobIntervals.TempSweeper) * time.Second,
		"imageCleanup":   time.Duration(cfg.JobIntervals.ImageCleanup) * time.Second,
		"reconciler":     time.Duration(cfg.JobIntervals.Reconciler) * time.Second,
		"cacheRebuilder": time.Duration(cfg.JobIntervals.CacheRebuilder) * time.Second,
		"logPurging":     time.Duration(cfg.JobIntervals.LogPurging) * time.Second,
		"importer":       time.Duration(cfg.ImportScanIntervalSeconds) * time.Second,
	}, time.Duration(cfg.TempFileMaxAgeSeconds)*time.Second, cfg.LogRetentionDays, cfg.Resolve(cfg.ImportFolder))

	runner := jobs.NewRunner()
	runner.Add(&jobs.Scanner{Library: lib, Live: live})
	runner.Add(&jobs.LockReaper{Manager: lockMgr, Live: live, OnRelease: clearPersistedLock})
	runner.Add(&jobs.TempSweeper{Library: lib, Live: live})
	runner.Add(&jobs.Reconciler{Library: lib, Live: live, OnChange: func(id string) {}})
	if cfg.JobIntervals.ImageCleanup > 0 {
		runner.Add(&jobs.ImageCleanup{Library: lib, Live: live})
	}
	if cfg.JobIntervals.CacheRebuilder > 0 {
		runner.Add(&jobs.CacheRebuilder{Live: live})
	}
	if cfg.JobIntervals.LogPurging > 0 {
		runner.Add(&jobs.LogPurging{SystemLog: systemLog, ActionsLog: actionsLog, Live: live})
	}
	if cfg.ImportScanIntervalSeconds > 0 {
		runner.Add(&jobs.Importer{
			Library:       lib,
			Live:          live,
			Logger:        systemLog,
			PreApprovedTags: cfg.PreApprovedTags,
			TagsPolicy:    string(cfg.TagsPolicy()),
		})
	}

	rayomdPath := &api.AtomicString{}
	rayomdPath.Set(cfg.Resolve(cfg.RayomdPath))
	templatesDir := &api.AtomicString{}
	templatesDir.Set(cfg.Resolve(cfg.TemplateDirectory))
	defaultTemplate := &api.AtomicString{}
	defaultTemplate.Set(cfg.DefaultTemplate)

	deps := api.Deps{
		Library:    lib,
		Meta:       metaSvc,
		LockMgr:    lockMgr,
		Accounts:   accounts,
		ActionsLog: actionsLog,
		RayomdPath:     rayomdPath,
		TemplatesDir:    templatesDir,
		DefaultTemplate: defaultTemplate,
		Tags:            tagRegistry,
		MaxVersionsPerDocument: maxVersions,
		Mgmt: &api.MgmtDeps{
			Runner:     runner,
			Live:       live,
			LockMgr:    lockMgr,
			SystemLog:  systemLog,
			ActionsLog: actionsLog,
			ConfigPath: *configPath,
			Tags:       tagRegistry,
			SystemTagsFile: cfg.Resolve(cfg.SystemTagsFile),
			RayomdPath: rayomdPath,
			TemplatesDir: templatesDir,
			DefaultTemplate: defaultTemplate,
			MaxVersionsPerDocument: maxVersions,
		},
	}
	handlers := api.NewHandlers(deps)

	// Optional cache (spec §11)
	if cfg.CacheDB != "" {
		if _, err := cache.Open(cfg.Resolve(cfg.CacheDB)); err != nil {
			log.Printf("cache unavailable (non-fatal): %v", err)
		}
	}

	// Startup reconciliation + startup scans (spec §10): re-inject valid persisted
	// locks, then run every job once in its own goroutine so the library is
	// scanned immediately.
	ids, err := lib.List()
	if err == nil {
		for _, id := range ids {
			folder, err := library.ResolveExisting(lib.Root, id)
			if err != nil {
				continue
			}
			meta, err := metadata.Load(folder, cfg.PreApprovedTags, string(cfg.TagsPolicy()))
			if err != nil {
				continue
			}
			if meta.LockedBy == "" || meta.LockedAt == nil || meta.LockExpiresAt == nil {
				continue
			}
			lock := &locks.Lock{LockedBy: meta.LockedBy, LockedAt: *meta.LockedAt, LockExpiresAt: *meta.LockExpiresAt}
			if lockMgr.ValidateOnStartup(id, lock) == nil {
				clearPersistedLock(id)
			}
		}
	}

	runner.Start()
	defer runner.Stop()
	runner.RunAllNow()

	var apiHandler http.Handler = http.HandlerFunc(handlers.Handle)
	if cfg.AuthMode == config.AuthModeDev {
		apiHandler = auth.DevMiddleware(accounts, apiHandler)
	}
	srv := api.New(cfg.Resolve(cfg.WebRoot), apiHandler)
	if cfg.AuthMode == config.AuthModeDev {
		srv.NoCache = true
	}

	log.Printf("mark-it-down listening on %s (web: %s, library: %s)", cfg.ListenAddr, cfg.Resolve(cfg.WebRoot), lib.Root)
	systemLog.Info("mark-it-down starting up: web=%s library=%s", cfg.Resolve(cfg.WebRoot), lib.Root)
	log.Fatal(http.ListenAndServe(cfg.ListenAddr, srv.Handler()))
}
