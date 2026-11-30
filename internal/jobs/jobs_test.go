package jobs

import (
	"fmt"
	"testing"
	"time"
)

type stubJob struct {
	name     string
	interval time.Duration
	runs     chan struct{}
}

func (j *stubJob) Name() string          { return j.name }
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
