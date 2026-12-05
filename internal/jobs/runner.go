// Package jobs implements the scheduled jobs (spec §10).
// Jobs run in-process, interval-driven, and never crash the process.
package jobs

import (
	"fmt"
	"sync"
	"time"

	"github.com/mark-it-down/mark-it-down/internal/logging"
)

// Job is a single scheduled task.
type Job interface {
	// Name is the job identifier (spec §10).
	Name() string
	// Interval is the minimum time between runs.
	Interval() time.Duration
	// Run executes the job once. Failures are logged, not fatal.
	Run() error
}

// JobStatus is the runtime state of one job (used by the management page).
type JobStatus struct {
	Name           string     `json:"name"`
	IntervalSecs   int        `json:"intervalSeconds"`
	LastRunAt      *time.Time `json:"lastRunAt,omitempty"`
	LastStatus     string     `json:"lastStatus"` // "never" | "ok" | "failed" | "panicked"
	LastError      string     `json:"lastError,omitempty"`
	LastDurationMs int64      `json:"lastDurationMs"`
	RunCount       int        `json:"runCount"`
	ManualRuns     int        `json:"manualRuns"`
	SkippedRuns    int        `json:"skippedRuns"`
}

// Live holds mutable tunables shared with the scheduler and the management
// API. When the config is edited via the management page, the new values are
// pushed here; jobs and the runner read them live (no restart required).
type Live struct {
	mu                   sync.RWMutex
	intervals            map[string]time.Duration // job name -> interval
	tempMaxAge           time.Duration
	logRetentionDays     int
	deletedRetentionDays int
	importFolder         string
}

// NewLive builds a Live with the given interval map (job name -> interval)
// and defaults. The map is copied. The default trash-retention window is
// 30 days; use SetDeletedRetentionDays to configure it.
func NewLive(intervals map[string]time.Duration, tempMaxAge time.Duration, logRetentionDays int, deletedRetentionDays int, importFolder string) *Live {
	cp := make(map[string]time.Duration, len(intervals))
	for k, v := range intervals {
		cp[k] = v
	}
	if logRetentionDays <= 0 {
		logRetentionDays = 14
	}
	if deletedRetentionDays <= 0 {
		deletedRetentionDays = 30
	}
	return &Live{intervals: cp, tempMaxAge: tempMaxAge, logRetentionDays: logRetentionDays, deletedRetentionDays: deletedRetentionDays, importFolder: importFolder}
}

// GetInterval returns the configured interval for a job (0 means "disabled").
func (l *Live) GetInterval(name string) time.Duration {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.intervals[name]
}

// SetInterval updates the interval for a job (replaces the current value).
// Returns false if the job is unknown.
func (l *Live) SetInterval(name string, d time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.intervals[name]; !ok {
		return false
	}
	l.intervals[name] = d
	return true
}

// Intervals returns a snapshot of the current intervals (name -> duration).
func (l *Live) Intervals() map[string]time.Duration {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make(map[string]time.Duration, len(l.intervals))
	for k, v := range l.intervals {
		out[k] = v
	}
	return out
}

// TempMaxAge returns the temp-file age threshold.
func (l *Live) TempMaxAge() time.Duration {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.tempMaxAge
}

// SetTempMaxAge updates the temp-file age threshold.
func (l *Live) SetTempMaxAge(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tempMaxAge = d
}

// LogRetentionDays returns the log retention window in days.
func (l *Live) LogRetentionDays() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.logRetentionDays
}

// SetLogRetentionDays updates the log retention window in days.
func (l *Live) SetLogRetentionDays(days int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if days < 1 {
		days = 1
	}
	l.logRetentionDays = days
}

// DeletedRetentionDays returns the number of days a trashed document is kept
// before the purging job removes it for good.
func (l *Live) DeletedRetentionDays() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.deletedRetentionDays <= 0 {
		return 30
	}
	return l.deletedRetentionDays
}

// SetDeletedRetentionDays updates the trash retention window in days.
func (l *Live) SetDeletedRetentionDays(days int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if days < 1 {
		days = 1
	}
	l.deletedRetentionDays = days
}

// ImportFolder returns the configured import folder (relative to app root).
func (l *Live) ImportFolder() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.importFolder
}

// SetImportFolder updates the import folder.
func (l *Live) SetImportFolder(folder string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.importFolder = folder
}

// Runner ticks all registered jobs on their configured intervals.
type Runner struct {
	mu       sync.Mutex
	jobs     []Job
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	statsMu  sync.Mutex
	stats    map[string]*jobStats
	// running tracks per-job execution so a slow run is never overlapped
	// by the next tick or a manual run (guarded by statsMu).
	running map[string]bool
	now     func() time.Time // test hook
	// Logger receives one line per job run (scheduled or manual) with the
	// outcome — optional; when nil, no logging is performed.
	Logger *logging.Logger
}

// SetLogger attaches a logger that records each job run (scheduled or
// manual) and its outcome.
func (r *Runner) SetLogger(l *logging.Logger) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Logger = l
}

type jobStats struct {
	lastRunAt    time.Time
	lastStatus   string // "ok" | "failed" | "panicked"
	lastError    string
	lastDuration time.Duration
	runCount     int
	manualRuns   int
	skippedRuns  int
}

// NewRunner creates a Runner.
func NewRunner() *Runner {
	return &Runner{
		stop:    make(chan struct{}),
		wg:      sync.WaitGroup{},
		stats:   map[string]*jobStats{},
		running: map[string]bool{},
		now:     time.Now,
	}
}

// Add registers a job (idempotent by name).
func (r *Runner) Add(j Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.jobs {
		if existing.Name() == j.Name() {
			return
		}
	}
	r.jobs = append(r.jobs, j)
}

// Jobs returns a snapshot of registered job names.
func (r *Runner) Jobs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.jobs))
	for _, j := range r.jobs {
		names = append(names, j.Name())
	}
	return names
}

// Start launches the scheduler.
func (r *Runner) Start() {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.loop()
	}()
}

// Stop gracefully shuts down the scheduler. Safe to call more than once.
func (r *Runner) Stop() {
	r.stopOnce.Do(func() { close(r.stop) })
	r.wg.Wait()
}

// RunAllNow fires each registered job once in its own goroutine. Used at
// startup so the library is scanned immediately (spec §10).
func (r *Runner) RunAllNow() {
	r.mu.Lock()
	jobs := make([]Job, len(r.jobs))
	copy(jobs, r.jobs)
	r.mu.Unlock()
	for _, j := range jobs {
		go r.runJob(j, false)
	}
}

// RunNow fires a single registered job once immediately (manual invocation).
// Returns false if the job is unknown.
func (r *Runner) RunNow(name string) bool {
	r.mu.Lock()
	var target Job
	for _, j := range r.jobs {
		if j.Name() == name {
			target = j
			break
		}
	}
	r.mu.Unlock()
	if target == nil {
		return false
	}
	go r.runJob(target, true)
	return true
}

// Status returns the recorded runtime state of every registered job.
func (r *Runner) Status() []JobStatus {
	r.mu.Lock()
	jobs := make([]Job, len(r.jobs))
	copy(jobs, r.jobs)
	r.mu.Unlock()
	r.statsMu.Lock()
	stats := make(map[string]*jobStats, len(r.stats))
	for k, v := range r.stats {
		cp := *v
		stats[k] = &cp
	}
	r.statsMu.Unlock()
	out := make([]JobStatus, 0, len(jobs))
	for _, j := range jobs {
		st := JobStatus{
			Name:         j.Name(),
			IntervalSecs: int(j.Interval().Seconds()),
			LastStatus:   "never",
		}
		if s, ok := stats[j.Name()]; ok {
			if !s.lastRunAt.IsZero() {
				at := s.lastRunAt
				st.LastRunAt = &at
			}
			if s.lastStatus != "" {
				st.LastStatus = s.lastStatus
			}
			st.LastError = s.lastError
			st.LastDurationMs = s.lastDuration.Milliseconds()
			st.RunCount = s.runCount
			st.ManualRuns = s.manualRuns
			st.SkippedRuns = s.skippedRuns
		}
		out = append(out, st)
	}
	return out
}

func (r *Runner) loop() {
	last := map[string]time.Time{}
	for {
		select {
		case <-r.stop:
			return
		case <-time.After(50 * time.Millisecond):
		}
		r.mu.Lock()
		jobs := make([]Job, len(r.jobs))
		copy(jobs, r.jobs)
		r.mu.Unlock()
		now := r.now()
		for _, j := range jobs {
			interval := j.Interval()
			if interval <= 0 {
				continue
			}
			lastAt, ok := last[j.Name()]
			if !ok {
				// first tick for this job: schedule the next fire, don't fire now
				last[j.Name()] = now
				continue
			}
			if now.Sub(lastAt) < interval {
				continue
			}
			last[j.Name()] = now
			go r.runJob(j, false)
		}
	}
}

func (r *Runner) record(j Job, manual bool, started time.Time, status string, errMsg string) {
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	s := r.stats[j.Name()]
	if s == nil {
		s = &jobStats{}
		r.stats[j.Name()] = s
	}
	s.lastRunAt = started
	s.lastStatus = status
	s.lastError = errMsg
	s.lastDuration = r.now().Sub(started)
	s.runCount++
	if manual {
		s.manualRuns++
	}
}

func (r *Runner) runJob(j Job, manual bool) {
	// Never overlap a job with itself: if a run is already in flight
	// (slow tick, concurrent manual invocation), skip and count it.
	r.statsMu.Lock()
	if r.running[j.Name()] {
		s := r.stats[j.Name()]
		if s == nil {
			s = &jobStats{}
			r.stats[j.Name()] = s
		}
		s.skippedRuns++
		r.statsMu.Unlock()
		return
	}
	r.running[j.Name()] = true
	r.statsMu.Unlock()
	defer func() {
		r.statsMu.Lock()
		r.running[j.Name()] = false
		r.statsMu.Unlock()
	}()

	started := r.now()
	status := "ok"
	errMsg := ""
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				status = "panicked"
				errMsg = fmt.Sprintf("%v", rec)
			}
		}()
		if err := j.Run(); err != nil {
			status = "failed"
			errMsg = err.Error()
		}
	}()
	r.record(j, manual, started, status, errMsg)
	r.logRun(j, manual, started, status, errMsg)
}

// logRun writes one line per job run (scheduled or manual) to the system
// log: name, mode, outcome, duration and error (if any).
func (r *Runner) logRun(j Job, manual bool, started time.Time, status string, errMsg string) {
	r.mu.Lock()
	logger := r.Logger
	r.mu.Unlock()
	if logger == nil {
		return
	}
	mode := "scheduled"
	if manual {
		mode = "manual"
	}
	dur := r.now().Sub(started)
	if status == "ok" {
		logger.Info("job %s completed (%s, %s)", j.Name(), mode, dur.Round(time.Millisecond))
		return
	}
	if status == "panicked" {
		logger.Error("job %s panicked (%s, %s): %s", j.Name(), mode, dur.Round(time.Millisecond), errMsg)
		return
	}
	logger.Error("job %s failed (%s, %s): %s", j.Name(), mode, dur.Round(time.Millisecond), errMsg)
}

// RunnerCount is a test helper.
func (r *Runner) RunnerCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.jobs)
}
