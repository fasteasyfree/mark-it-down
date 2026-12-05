package jobs

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type stubJob struct {
	name     string
	interval time.Duration
	runs     chan struct{}
}

func (j *stubJob) Name() string            { return j.name }
func (j *stubJob) Interval() time.Duration { return j.interval }
func (j *stubJob) Run() error {
	close(j.runs) // signals run
	return nil
}

func TestRunnerStartsAndStops(t *testing.T) {
	r := NewRunner()
	r.Add(&stubJob{name: "test", interval: 50 * time.Millisecond, runs: make(chan struct{}, 1)})
	r.Start()
	<-r.jobs[0].(*stubJob).runs
	r.Stop()
}

func TestRunnerDedup(t *testing.T) {
	r := NewRunner()
	j := &stubJob{name: "dup", interval: time.Hour}
	r.Add(j)
	r.Add(j) // duplicate ignored
	if len(r.Jobs()) != 1 {
		t.Fatalf("jobs = %v", r.Jobs())
	}
}

func TestRunnerJobsList(t *testing.T) {
	r := NewRunner()
	r.Add(&stubJob{name: "a", interval: time.Hour})
	r.Add(&stubJob{name: "b", interval: time.Hour})
	if len(r.Jobs()) != 2 {
		t.Fatalf("jobs = %v", r.Jobs())
	}
}

func TestRunnerCount(t *testing.T) {
	r := NewRunner()
	r.Add(&stubJob{name: "x", interval: time.Hour})
	r.Add(&stubJob{name: "y", interval: time.Hour})
	if r.RunnerCount() != 2 {
		t.Fatalf("count = %d", r.RunnerCount())
	}
}

var _ = fmt.Sprintf

// liveIntervalJob reads its interval from a *Live so tests can change it
// at runtime (the way the management page does).
type liveIntervalJob struct {
	name string
	live *Live
	runs chan struct{}
}

func (j *liveIntervalJob) Name() string            { return j.name }
func (j *liveIntervalJob) Interval() time.Duration { return j.live.GetInterval(j.name) }
func (j *liveIntervalJob) Run() error {
	select {
	case j.runs <- struct{}{}:
	default:
	}
	return nil
}

func TestLiveIntervalChangeTakesEffect(t *testing.T) {
	live := NewLive(map[string]time.Duration{"x": time.Hour}, time.Hour, 14, 30, "import")
	j := &liveIntervalJob{name: "x", live: live, runs: make(chan struct{}, 8)}
	r := NewRunner()
	r.Add(j)
	r.Start()
	// nothing fires at an hour
	select {
	case <-j.runs:
		t.Fatal("job should not fire at 1h interval")
	case <-time.After(200 * time.Millisecond):
	}
	// shorten the interval live → the job should fire
	live.SetInterval("x", 30*time.Millisecond)
	select {
	case <-j.runs:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not fire after live interval change")
	}
	r.Stop()
}

func TestRunNowManualInvocation(t *testing.T) {
	j := &liveIntervalJob{name: "x", live: NewLive(map[string]time.Duration{"x": time.Hour}, time.Hour, 14, 30, "import"), runs: make(chan struct{}, 8)}
	r := NewRunner()
	r.Add(j)
	r.Start()
	defer r.Stop()
	if !r.RunNow("x") {
		t.Fatal("RunNow(x) returned false, want true")
	}
	select {
	case <-j.runs:
	case <-time.After(2 * time.Second):
		t.Fatal("manual run did not fire")
	}
	st := r.Status()
	if len(st) != 1 {
		t.Fatalf("status = %v", st)
	}
	if st[0].LastStatus != "ok" {
		t.Fatalf("last status = %s, want ok", st[0].LastStatus)
	}
	if st[0].ManualRuns != 1 {
		t.Fatalf("manual runs = %d, want 1", st[0].ManualRuns)
	}
	if st[0].LastRunAt == nil {
		t.Fatal("last run time should be recorded")
	}
}

func TestRunNowUnknownJob(t *testing.T) {
	r := NewRunner()
	if r.RunNow("nope") {
		t.Fatal("RunNow for unknown job should return false")
	}
}

func TestStatusNeverRun(t *testing.T) {
	j := &liveIntervalJob{name: "y", live: NewLive(map[string]time.Duration{"y": time.Hour}, time.Hour, 14, 30, "import"), runs: make(chan struct{}, 8)}
	r := NewRunner()
	r.Add(j)
	st := r.Status()
	if st[0].LastStatus != "never" {
		t.Fatalf("last status = %s, want never", st[0].LastStatus)
	}
	if st[0].RunCount != 0 {
		t.Fatalf("run count = %d, want 0", st[0].RunCount)
	}
}

type slowJob struct {
	name    string
	delay   time.Duration
	cur     int64
	maxCur  int64
	runCnt  int64
	skipsCh chan struct{}
}

func (j *slowJob) Name() string            { return j.name }
func (j *slowJob) Interval() time.Duration { return 20 * time.Millisecond }
func (j *slowJob) Run() error {
	c := atomic.AddInt64(&j.cur, 1)
	for {
		m := atomic.LoadInt64(&j.maxCur)
		if c <= m || atomic.CompareAndSwapInt64(&j.maxCur, m, c) {
			break
		}
	}
	atomic.AddInt64(&j.runCnt, 1)
	time.Sleep(j.delay)
	atomic.AddInt64(&j.cur, -1)
	return nil
}

// A slow job must never overlap with itself: ticks and manual runs that
// arrive mid-run are skipped and counted.
func TestRunnerNeverOverlapsSameJob(t *testing.T) {
	j := &slowJob{name: "slow", delay: 80 * time.Millisecond}
	r := NewRunner()
	r.Add(j)
	r.Start()
	time.Sleep(300 * time.Millisecond)
	// Manual runs while in-flight are also skipped, not queued.
	r.RunNow("slow")
	time.Sleep(50 * time.Millisecond)
	r.Stop()
	if got := atomic.LoadInt64(&j.maxCur); got != 1 {
		t.Fatalf("max concurrent runs = %d, want 1", got)
	}
	st := r.Status()
	var skipped int
	for _, s := range st {
		if s.Name == "slow" {
			skipped = s.SkippedRuns
		}
	}
	if skipped == 0 {
		t.Fatalf("expected skippedRuns > 0, status = %+v", st)
	}
}

// Stop is safe to call more than once.
func TestRunnerDoubleStop(t *testing.T) {
	r := NewRunner()
	r.Start()
	r.Stop()
	r.Stop() // must not panic
}
