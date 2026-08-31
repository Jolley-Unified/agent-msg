package messenger

import (
	"errors"
	"fmt"

	"github.com/joshuajolley/agent-msg/internal/flock"
)

// TargetLock serializes sends to one pane.
//
// Injecting is a read-modify-write on a shared mutable thing — the prompt buffer — spread
// over several hundred milliseconds of clear, type, verify, submit, restore. Two senders
// interleaving there do real damage: one clears the buffer the other just filled, and the
// clear keystroke lands as an interrupt on whatever turn is running. Nothing about that
// is theoretical; it is what happens when a Stop hook and a PostCompact hook both wait for
// the same pane to go idle and then wake up together.
//
// The mechanism itself lives in internal/flock, shared with the event log, so the binary
// has one locking scheme rather than one per caller.
type TargetLock struct {
	held *flock.Lock
}

// AcquireTargetLock blocks until this process holds the lock for target, or the deadline
// fires. A timeout is reported in the sender's terms, because "lock timeout" tells a user
// nothing about what to do next.
//
// Exported because `answer` drives the same pane through the same read-modify-write, and
// two of these conventions would be one too many: the lock only serializes anything if
// every writer names it the same way, and a second package deriving the path itself is
// exactly the silent drift SendInFlight's comment already records.
func AcquireTargetLock(target string, deadline <-chan struct{}) (*TargetLock, error) {
	path, err := lockPath(target)
	if err != nil {
		return nil, err
	}
	held, err := flock.Acquire(path, deadline)
	if errors.Is(err, flock.ErrTimeout) {
		return nil, fmt.Errorf("timed out waiting for another agent-msg to finish sending to %s", target)
	}
	if err != nil {
		return nil, err
	}
	return &TargetLock{held: held}, nil
}

// Release drops the lock. Safe on a nil receiver so a deferred release can be written
// before the acquire's error is handled.
func (l *TargetLock) Release() {
	if l == nil {
		return
	}
	l.held.Release()
}

// lockPath names the lock file for a target.
func lockPath(target string) (string, error) {
	return flock.PathFor(target)
}

// SendInFlight reports whether a send already owns this pane.
//
// Exported so the guard can ask without knowing how a send names its lock. It used to
// derive the key itself, which meant the guard's "a request is already outstanding"
// suppression depended on computing a byte-identical path to this package's private
// convention — and would have failed silently, as "no send in flight" forever, the first
// time that convention changed.
//
// The lock is taken before the readiness wait, so it is held for a send's entire life
// including the whole wait-for-idle. That makes it a precise signal rather than a
// narrow window: a queued send waiting out 900 seconds still reads as in flight.
func SendInFlight(target string) (bool, error) {
	path, err := lockPath(target)
	if err != nil {
		return false, err
	}
	lock, free, err := flock.TryAcquire(path)
	if err != nil {
		return false, err
	}
	if !free {
		return true, nil
	}
	// Held for an instant only: keeping it would deadlock the very send the caller is
	// about to start.
	lock.Release()
	return false, nil
}
