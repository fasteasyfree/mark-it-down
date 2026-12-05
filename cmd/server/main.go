// Command server is the Mark It Down entry point.
// See technical-spec.md §1 and development-plan.md Phase 0.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/api"
	"github.com/mark-it-down/mark-it-down/internal/auth"
	"github.com/mark-it-down/mark-it-down/internal/config"
	"github.com/mark-it-down/mark-it-down/internal/images"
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
	developerMode := flag.Bool("developer-mode", false, "enable developer mode (prints a developer-mode banner at startup)")
	dashD := flag.Bool("d", false, "enable developer mode (alias for --developer-mode)")
	help := flag.Bool("h", false, "show available options")
	question := flag.Bool("?", false, "show available options")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [options]\n\nAvailable options:\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()

	if *help || *question {
		flag.Usage()
		os.Exit(0)
	}
	developerModeEnabled := *developerMode || *dashD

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

	// Developer mode: indicate the run at the console (and the system log
	// below) so the audience of the running process is unambiguous.
	if developerModeEnabled {
		log.Printf("developer mode: enabled (--developer-mode)")
	}

	// Localhost-bind safety check (spec §9) applies to BOTH modes: the app
	// is designed to sit behind a same-host reverse proxy (IIS/ARR), never
	// exposed directly — in iis mode a directly reachable port would defeat
	// the proxy-token trust model.
	{
		host, _, err := net.SplitHostPort(cfg.ListenAddr)
		if err != nil {
			host = cfg.ListenAddr // no port; use the string as-is
		}
		if err := auth.EnsureDevMode(host); err != nil {
			log.Fatalf("refusing to bind %q: %v", cfg.ListenAddr, err)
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
	maxSupplementary := new(atomic.Int64)
	maxSupplementary.Store(int64(cfg.MaxSupplementaryMiB) * 1024 * 1024)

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
		// Tolerant load: this is a read/cleanup path — a policy-violating
		// or stale meta.json must not prevent clearing an expired lock.
		meta, err := metadata.LoadTolerant(folder)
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
		"scanner":      time.Duration(cfg.JobIntervals.Scanner) * time.Second,
		"lockReaper":   time.Duration(cfg.JobIntervals.LockReaper) * time.Second,
		"tempSweeper":  time.Duration(cfg.JobIntervals.TempSweeper) * time.Second,
		"linkCleanup":  time.Duration(cfg.JobIntervals.LinkCleanup) * time.Second,
		"logPurging":   time.Duration(cfg.JobIntervals.LogPurging) * time.Second,
		"deletedPurge": time.Duration(cfg.JobIntervals.DeletedPurge) * time.Second,
		"importer":     time.Duration(cfg.ImportScanIntervalSeconds) * time.Second,
	}, time.Duration(cfg.TempFileMaxAgeSeconds)*time.Second, cfg.LogRetentionDays, cfg.DeletedDocumentsRetentionDays, cfg.Resolve(cfg.ImportFolder))
	live.SetDeletedRetentionDays(cfg.DeletedDocumentsRetentionDays)

	runner := jobs.NewRunner()
	runner.Add(&jobs.Scanner{Library: lib, Live: live})
	runner.Add(&jobs.LockReaper{Manager: lockMgr, Live: live, OnRelease: clearPersistedLock})
	runner.Add(&jobs.TempSweeper{Library: lib, Live: live})
	if cfg.JobIntervals.LinkCleanup > 0 {
		runner.Add(&jobs.LinkCleanup{Library: lib, Live: live, Cleanup: images.Cleanup})
	}
	if cfg.JobIntervals.LogPurging > 0 {
		runner.Add(&jobs.LogPurging{SystemLog: systemLog, ActionsLog: actionsLog, Live: live})
	}
	if cfg.JobIntervals.DeletedPurge > 0 {
		runner.Add(&jobs.DeletedPurge{Library: lib, Live: live})
	}
	// The importer is always registered; interval 0 simply disables it
	// (Runner.loop skips disabled jobs), so raising importScanIntervalSeconds
	// via the management page takes effect without a restart.
	runner.Add(&jobs.Importer{
		Library:         lib,
		Live:            live,
		Logger:          systemLog,
		PreApprovedTags: cfg.PreApprovedTags,
		TagsPolicy:      string(cfg.TagsPolicy()),
	})

	rayomdPath := &api.AtomicString{}
	rayomdPath.Set(cfg.Resolve(cfg.RayomdPath))
	templatesDir := &api.AtomicString{}
	templatesDir.Set(cfg.Resolve(cfg.TemplateDirectory))
	defaultTemplate := &api.AtomicString{}
	defaultTemplate.Set(cfg.DefaultTemplate)

	deps := api.Deps{
		Library:                lib,
		Meta:                   metaSvc,
		LockMgr:                lockMgr,
		Accounts:               accounts,
		ActionsLog:             actionsLog,
		RayomdPath:             rayomdPath,
		TemplatesDir:           templatesDir,
		DefaultTemplate:        defaultTemplate,
		Tags:                   tagRegistry,
		MaxVersionsPerDocument: maxVersions,
		MaxSupplementaryBytes:  maxSupplementary,
		// Claims are enforced in both modes: dev via X-Dev-User, iis via the
		// trusted reverse-proxy headers (IISMiddleware below).
		RequireAuth: true,
		Mgmt: &api.MgmtDeps{
			Runner:                 runner,
			Live:                   live,
			LockMgr:                lockMgr,
			SystemLog:              systemLog,
			ActionsLog:             actionsLog,
			ConfigPath:             *configPath,
			Tags:                   tagRegistry,
			SystemTagsFile:         cfg.Resolve(cfg.SystemTagsFile),
			RayomdPath:             rayomdPath,
			TemplatesDir:           templatesDir,
			DefaultTemplate:        defaultTemplate,
			MaxVersionsPerDocument: maxVersions,
			MaxSupplementaryBytes:  maxSupplementary,
		},
	}
	handlers := api.NewHandlers(deps)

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
			meta, err := metadata.LoadTolerant(folder)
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

	// Record every job run (scheduled or manual) in the system log.
	runner.SetLogger(systemLog)
	if developerModeEnabled {
		systemLog.Info("developer mode enabled (--developer-mode)")
	}

	runner.Start()
	defer runner.Stop()
	runner.RunAllNow()

	var apiHandler http.Handler = http.HandlerFunc(handlers.Handle)
	switch cfg.AuthMode {
	case config.AuthModeIIS:
		apiHandler = auth.IISMiddleware(auth.IISOptions{
			UserHeader:     cfg.IISAuth.UserHeader,
			GroupsHeader:   cfg.IISAuth.GroupsHeader,
			SharedSecret:   cfg.IISAuth.SharedSecret,
			ExpectedGroups: cfg.ExpectedGroups,
			FallbackRole:   auth.Role(cfg.IISAuth.FallbackRole),
		}, apiHandler)
	default: // dev
		apiHandler = auth.DevMiddleware(accounts, apiHandler)
	}
	srv := api.New(cfg.Resolve(cfg.WebRoot), apiHandler)
	if cfg.AuthMode == config.AuthModeDev {
		srv.NoCache = true
	}

	log.Printf("mark-it-down listening on %s (web: %s, library: %s)", cfg.ListenAddr, cfg.Resolve(cfg.WebRoot), lib.Root)
	systemLog.Info("mark-it-down starting up: web=%s library=%s", cfg.Resolve(cfg.WebRoot), lib.Root)
	// Explicit server with timeouts (round 2 review item 13): bound slow
	// clients. WriteTimeout must exceed the rayomd PDF export budget (60s)
	// plus zipping headroom.
	srvHTTP := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      180 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Fatal(srvHTTP.ListenAndServe())
}
