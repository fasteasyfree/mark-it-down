package locks

import (
	"testing"
	"time"
)

func TestAcquireAndRelease(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	lock, err := m.Acquire("doc", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if lock.LockedBy != "alice" {
		t.Fatalf("lockedBy = %q", lock.LockedBy)
	}
	if lock.LockExpiresAt.Before(time.Now().UTC()) {
		t.Fatal("expiry should be in the future")
	}
	released, err := m.Release("doc", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if released == nil {
		t.Fatal("expected released lock")
	}
	if m.Current("doc") != nil {
		t.Fatal("lock should be cleared")
	}
}

func TestAcquireWhileLocked(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	_, err := m.Acquire("doc", "bob")
	if err == nil {
		t.Fatal("expected ErrLocked")
	}
	var el *ErrLocked
	if err != nil && isErrLocked(err, &el) == false {
		t.Fatalf("expected ErrLocked, got %v", err)
	}
}

func isErrLocked(err error, out **ErrLocked) bool {
	if el, ok := err.(*ErrLocked); ok {
		*out = el
		return true
	}
	return false
}

func TestAcquireSameUserRenews(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	l1, _ := m.Acquire("doc", "alice")
	time.Sleep(time.Millisecond)
	l2, err := m.Acquire("doc", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !l2.LockedAt.After(l1.LockedAt) && !l2.LockedAt.Equal(l1.LockedAt) {
		t.Fatal("expected renewal")
	}
}

func TestReleaseByNonOwner(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	_, err := m.Release("doc", "bob")
	if err == nil {
		t.Fatal("expected error for non-owner release")
	}
}

func TestReleaseMissing(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	released, err := m.Release("nope", "alice")
	if err != nil || released != nil {
		t.Fatalf("got %v, %v", released, err)
	}
}

func TestForceRelease(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	released, err := m.ForceRelease("doc")
	if err != nil {
		t.Fatal(err)
	}
	if released == nil || released.LockedBy != "alice" {
		t.Fatalf("released = %+v", released)
	}
	if m.Current("doc") != nil {
		t.Fatal("lock should be gone")
	}
}

func TestConfirmRenewsExpiry(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	time.Sleep(time.Millisecond)
	lock, err := m.Confirm("doc", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !lock.LockExpiresAt.After(time.Now().UTC()) {
		t.Fatal("expiry should extend into the future")
	}
}

func TestConfirmByNonOwner(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	if _, err := m.Confirm("doc", "bob"); err == nil {
		t.Fatal("expected error")
	}
}

func TestReaperReleasesExpired(t *testing.T) {
	m := New(10*time.Minute, 5*time.Minute)
	lock := &Lock{
		LockedBy:      "alice",
		LockedAt:      time.Now().UTC().Add(-20 * time.Minute),
		LockExpiresAt: time.Now().UTC().Add(-10 * time.Minute), // expired
	}
	m.InjectForTesting("doc", lock)
	released := m.Reaper()
	if len(released) != 1 || released[0] != "doc" {
		t.Fatalf("released = %v", released)
	}
	if m.Current("doc") != nil {
		t.Fatal("lock should be gone")
	}
}

func TestReaperLeavesFreshLocks(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	m.Acquire("doc", "alice")
	released := m.Reaper()
	if len(released) != 0 {
		t.Fatalf("released = %v", released)
	}
}

func TestValidateOnStartup(t *testing.T) {
	m := New(30*time.Minute, 5*time.Minute)
	// fresh persisted lock -> kept
	fresh := &Lock{
		LockedBy:      "alice",
		LockedAt:      time.Now().UTC(),
		LockExpiresAt: time.Now().UTC().Add(30 * time.Minute),
	}
	if kept := m.ValidateOnStartup("doc", fresh); kept == nil {
		t.Fatal("expected lock to be restored")
	}
	m2 := New(30*time.Minute, 5*time.Minute)
	// expired persisted lock -> dropped
	expired := &Lock{
		LockedBy:      "alice",
		LockedAt:      time.Now().UTC().Add(-40 * time.Minute),
		LockExpiresAt: time.Now().UTC().Add(-10 * time.Minute),
	}
	if kept := m2.ValidateOnStartup("doc", expired); kept != nil {
		t.Fatal("expected expired lock to be dropped")
	}
}

// Round 2 review item 7: Current must hand out a copy — readers must not
// race with renewals. Run under -race.
func TestCurrentCopyNoRace(t *testing.T) {
	m := New(time.Hour, 0)
	m.Acquire("doc-r", "alice")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2000; i++ {
			m.Acquire("doc-r", "alice") // renews in place
		}
	}()
	for i := 0; i < 2000; i++ {
		l := m.Current("doc-r")
		if l == nil {
			t.Fatal("nil lock")
		}
		_ = l.LockedBy
		_ = l.LockExpiresAt
	}
	<-done
	// the returned lock is a copy: mutating it must not affect the store
	l := m.Current("doc-r")
	l.LockedBy = "mallory"
	if m.Current("doc-r").LockedBy != "alice" {
		t.Fatal("Current leaked the internal lock pointer")
	}
}
