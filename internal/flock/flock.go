// Package flock serializes work across processes with an advisory file lock.
//
// The lock lives in the kernel, held against an open descriptor, so a process that dies
// mid-operation releases it on exit rather than leaving a lockfile that blocks everyone
// forever. That property is why this is an flock and not a "create a file, delete it when
// done" scheme: the failure mode of the latter is a wedge that needs a human.
//
// Two callers use it — the sender serializing injections into one pane, and the event log
// serializing appends and rotation. They share this rather than growing a lock apiece,
// because two locking schemes in one binary is one more than anybody can reason about.
package flock

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Retry pacing for a blocked caller.
//
// One fixed interval cannot serve both users. The pane lock is held for the whole life of
// a send — often minutes, waiting for a turn to end — where polling every 200ms is right
// and polling faster is just wasted wakeups. An event-log append holds it for microseconds,
// and against a 200ms poll that means a contended writer needs a full interval to notice a
// lock that was free almost immediately: with twenty sessions appending at once, most of
// them exhausted their budget and their events were dropped.
//
// So: start fast and back off. A short hold hands over in about a millisecond, and a long
// one settles into the cheap interval within a few hundred.
const (
	minPollInterval = time.Millisecond
	maxPollInterval = 200 * time.Millisecond
)

// Lock is a held advisory lock. Release it exactly once, usually by defer.
type Lock struct {
	file *os.File
}

// Acquire blocks until this process holds the lock on path, or deadline fires.
//
// A nil deadline waits indefinitely. Callers that sit on a user-visible path should pass
// one; callers doing bounded local work need not.
func Acquire(path string, deadline <-chan struct{}) (*Lock, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", path, err)
	}

	wait := minPollInterval
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Lock{file: file}, nil
		}
		if err != syscall.EWOULDBLOCK {
			_ = file.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}

		select {
		case <-deadline:
			_ = file.Close()
			return nil, ErrTimeout
		case <-time.After(wait):
		}
		if wait < maxPollInterval {
			wait *= 2
		}
	}
}

// ErrTimeout reports that the deadline passed with the lock still held elsewhere.
// Callers wrap it with whatever their own timeout means to a user.
var ErrTimeout = fmt.Errorf("timed out waiting for lock")

// TryAcquire attempts the lock once and reports whether it was free.
//
// This is how a caller asks "is somebody already doing this?" without joining the queue.
// The guard uses it to notice a send already in flight to a pane: the sender holds its
// lock for the whole wait-for-idle, so a held lock is a precise "already asking" signal —
// and the file merely existing proves nothing, since it is created on first use and never
// removed.
func TryAcquire(path string) (lock *Lock, free bool, err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("lock %s: %w", path, err)
	}
	return &Lock{file: file}, true, nil
}

// Release drops the lock. Safe on a nil Lock.
func (l *Lock) Release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
}

// PathFor names a lock file for an arbitrary key.
//
// The name is hashed because the keys callers use — a tmux target, a file path — contain
// characters that are awkward in a filename. The mapping only has to be stable and
// collision-free, not readable.
func PathFor(key string) (string, error) {
	dir := filepath.Join(os.TempDir(), "agent-msg-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create lock dir: %w", err)
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".lock"), nil
}
