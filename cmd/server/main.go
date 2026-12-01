// Command server is the Mark It Down entry point.
// See technical-spec.md §1 and development-plan.md Phase 0.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/api"
	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/cache"
	"github.com/mark-it-down/mark-it-down/internal/config"
	"github.com/mark-it-down/mark-it-down/internal/jobs"
	"github.com/mark-it-down/mark-it-down/internal/library"
	"github.com/mark-it-down/mark-it-down/internal/locks"
	"github.com/mark-it-down/mark-it-down/internal/metadata"
)

func main() {
	configPath := flag.String("config", "conf/config.json", "path to config.json")
	flag.Parse()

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

	lib, err := library.New(cfg.LibraryFolder)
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
	deps := api.Deps{
		Library:  lib,
		Meta:     metaSvc,
		LockMgr:  lockMgr,
		Accounts: accounts,
	}
	handlers := api.NewHandlers(deps)

	// Optional cache (spec §11)
	if cfg.CacheDB != "" {
		if _, err := cache.Open(cfg.CacheDB); err != nil {
			log.Printf("cache unavailable (non-fatal): %v", err)
		}
	}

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

	// Scheduled jobs (spec §10)
	runner := jobs.NewRunner()
	runner.Add(&jobs.Scanner{Library: lib, Every: time.Duration(cfg.JobIntervals.Scanner) * time.Second})
	runner.Add(&jobs.LockReaper{Manager: lockMgr, Every: time.Duration(cfg.JobIntervals.LockReaper) * time.Second, OnRelease: clearPersistedLock})
	runner.Add(&jobs.TempSweeper{Library: lib, MaxAge: time.Duration(cfg.TempFileMaxAgeSeconds) * time.Second, Every: time.Duration(cfg.JobIntervals.TempSweeper) * time.Second})
	runner.Add(&jobs.Reconciler{Library: lib, Every: time.Duration(cfg.JobIntervals.Reconciler) * time.Second, OnChange: func(id string) {}})
	if cfg.JobIntervals.ImageCleanup > 0 {
		runner.Add(&jobs.ImageCleanup{Library: lib, Every: time.Duration(cfg.JobIntervals.ImageCleanup) * time.Second})
	}
	if cfg.JobIntervals.CacheRebuilder > 0 {
		runner.Add(&jobs.CacheRebuilder{Every: time.Duration(cfg.JobIntervals.CacheRebuilder) * time.Second})
	}
	runner.Start()
	defer runner.Stop()
	runner.RunAllNow()

	var apiHandler http.Handler = http.HandlerFunc(handlers.Handle)
	if cfg.AuthMode == config.AuthModeDev {
		apiHandler = auth.DevMiddleware(accounts, apiHandler)
	}
	srv := api.New(cfg.WebRoot, apiHandler)
	if cfg.AuthMode == config.AuthModeDev {
		srv.NoCache = true
	}

	log.Printf("mark-it-down listening on %s (web: %s, library: %s)", cfg.ListenAddr, cfg.WebRoot, lib.Root)
	log.Fatal(http.ListenAndServe(cfg.ListenAddr, srv.Handler()))
}
