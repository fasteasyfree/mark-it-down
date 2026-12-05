// Package locks implements document locking semantics (spec §2.5).
// Locks are persisted in meta.json and reconciled on startup.
package locks

import (
	"fmt"
	"sync"
	"time"
)

// Lock describes the current lock state of a document. It is stored in
// meta.json alongside the document (spec §2.5).
type Lock struct {
	LockedBy      string    `json:"lockedBy"`
	LockedAt      time.Time `json:"lockedAt"`
	LockExpiresAt time.Time `json:"lockExpiresAt"`
}

// Manager coordinates in-process lock state. The persisted source of truth
// is still meta.json; this is a fast read-through layer plus a mutex to
// serialize acquire/release (spec §8).
type Manager struct {
	ttl           time.Duration
	confirmWindow time.Duration
	mu            sync.Mutex
	inMemory      map[string]*Lock // id -> lock
}

// New builds a Manager with the given lock TTL and confirm-prompt window.
func New(lockTTL, confirmWindow time.Duration) *Manager {
	return &Manager{
		ttl:           lockTTL,
		confirmWindow: confirmWindow,
		inMemory:      map[string]*Lock{},
	}
}

// ErrLocked is returned when a document is already locked by another user.
type ErrLocked struct{ DocID string }

func (e *ErrLocked) Error() string {
	return fmt.Sprintf("document %q is locked", e.DocID)
}

func (e *ErrLocked) Is(err error) bool {
	_, ok := err.(*ErrLocked)
	return ok
}

// Acquire attempts to lock the document for user. If already locked by the
// same user, the lock is renewed. Otherwise ErrLocked is returned.
func (m *Manager) Acquire(docID, user string) (*Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing := m.inMemory[docID]; existing != nil {
		if existing.LockedBy == user {
			// renew
			now := time.Now().UTC()
			existing.LockedAt = now
			existing.LockExpiresAt = now.Add(m.ttl)
			return existing, nil
		}
		return nil, &ErrLocked{DocID: docID}
	}
	now := time.Now().UTC()
	lock := &Lock{
		LockedBy:      user,
		LockedAt:      now,
		LockExpiresAt: now.Add(m.ttl),
	}
	m.inMemory[docID] = lock
	return lock, nil
}

// Release releases the lock if the caller owns it. Returns the lock that was
// released (or nil if none existed).
func (m *Manager) Release(docID, user string) (*Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.inMemory[docID]
	if !ok {
		return nil, nil
	}
	if lock.LockedBy != user {
		return nil, fmt.Errorf("lock is held by %s, not %s", lock.LockedBy, user)
	}
	delete(m.inMemory, docID)
	return lock, nil
}

// ForceRelease releases a lock unconditionally. The temp file is NOT deleted
// (spec §2.5). Returns the released lock, or nil if none existed.
func (m *Manager) ForceRelease(docID string) (*Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.inMemory[docID]
	if !ok {
		return nil, nil
	}
	delete(m.inMemory, docID)
	return lock, nil
}

// Confirm extends a lock's expiry (user confirms they still need to edit).
// Returns the renewed lock.
func (m *Manager) Confirm(docID, user string) (*Lock, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.inMemory[docID]
	if !ok {
		return nil, fmt.Errorf("no lock for document %s", docID)
	}
	if lock.LockedBy != user {
		return nil, fmt.Errorf("lock held by %s", lock.LockedBy)
	}
	now := time.Now().UTC()
	lock.LockedAt = now
	lock.LockExpiresAt = now.Add(m.ttl)
	return lock, nil
}

// TTL returns the configured lock lifetime.
func (m *Manager) TTL() time.Duration { return m.ttl }

// ConfirmWindow returns the configured confirm-prompt window (how long
// before expiry the user is prompted to confirm they still need the lock).
func (m *Manager) ConfirmWindow() time.Duration { return m.confirmWindow }

// IsExpired reports whether a lock is past its expiry.
func (m *Manager) IsExpired(docID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.inMemory[docID]
	if !ok {
		return false
	}
	return time.Now().UTC().After(lock.LockExpiresAt)
}

// Reaper releases all expired locks. Returns the IDs of released locks.
func (m *Manager) Reaper() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var released []string
	now := time.Now().UTC()
	for id, lock := range m.inMemory {
		if now.After(lock.LockExpiresAt) {
			delete(m.inMemory, id)
			released = append(released, id)
		}
	}
	return released
}

// Current returns a COPY of the in-memory lock for a document, or nil.
// Copying matters: callers read the result without the manager mutex while
// Acquire/Confirm mutate the stored lock — handing out the pointer would be
// a data race.
func (m *Manager) Current(docID string) *Lock {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.inMemory[docID]
	if !ok {
		return nil
	}
	cp := *lock
	return &cp
}

// ValidateOnStartup reconciles a persisted lock (from meta.json) into
// in-memory state. Returns the lock if it was still valid, else nil.
func (m *Manager) ValidateOnStartup(docID string, persisted *Lock) *Lock {
	if persisted == nil {
		return nil
	}
	if time.Now().UTC().After(persisted.LockExpiresAt) {
		// Expired before restart — do not restore.
		return nil
	}
	m.mu.Lock()
	m.inMemory[docID] = persisted
	m.mu.Unlock()
	return persisted
}

// InjectForTesting seeds the in-memory state directly (used by startup
// reconciliation and tests).
func (m *Manager) InjectForTesting(docID string, lock *Lock) {
	m.mu.Lock()
	m.inMemory[docID] = lock
	m.mu.Unlock()
}

// Reset clears in-memory state. Used by tests.
func (m *Manager) Reset() {
	m.mu.Lock()
	m.inMemory = map[string]*Lock{}
	m.mu.Unlock()
}

// SetTTL updates the lock TTL (used when config changes are applied live).
func (m *Manager) SetTTL(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ttl = d
}

// SetConfirmWindow updates the lock confirm window (used live).
func (m *Manager) SetConfirmWindow(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.confirmWindow = d
}
