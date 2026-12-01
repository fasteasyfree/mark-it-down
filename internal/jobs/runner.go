// Package jobs implements the scheduled jobs (spec §10).
// Jobs run in-process, interval-driven, and never crash the process.
package jobs

import (
	"log"
	"sync"
	"time"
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

// Runner ticks all registered jobs on their configured intervals.
type Runner struct {
	mu   sync.Mutex
	jobs []Job
	stop chan struct{}
	wg   sync.WaitGroup
	log  *log.Logger
}

// NewRunner creates a Runner.
func NewRunner() *Runner {
	return &Runner{
		stop: make(chan struct{}),
		log:  log.Default(),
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

// Stop gracefully shuts down the scheduler.
func (r *Runner) Stop() {
	close(r.stop)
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
		go r.runJob(j)
	}
}

func (r *Runner) loop() {
	r.mu.Lock()
	jobs := make([]Job, len(r.jobs))
	copy(jobs, r.jobs)
	r.mu.Unlock()
	timers := map[string]<-chan time.Time{}
	for _, j := range jobs {
		timers[j.Name()] = time.After(j.Interval())
	}
	for {
		select {
		case <-r.stop:
			return
		default:
		}
		for _, j := range jobs {
			t := timers[j.Name()]
			if t == nil {
				continue
			}
			select {
			case <-t:
				go r.runJob(j)
				timers[j.Name()] = time.After(j.Interval())
			default:
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *Runner) runJob(j Job) {
	defer func() {
		if rec := recover(); rec != nil {
			r.log.Printf("job %s panicked: %v", j.Name(), rec)
		}
	}()
	if err := j.Run(); err != nil {
		r.log.Printf("job %s failed: %v", j.Name(), err)
	}
}

// RunnerCount is a test helper.
func (r *Runner) RunnerCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.jobs)
}
