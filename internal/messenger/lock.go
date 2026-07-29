package messenger

import (
	"errors"
	"fmt"

	"github.com/joshuajolley/agent-msg/internal/flock"
)

// targetLock serializes sends to one pane.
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
type targetLock struct {
	held *flock.Lock
}

// acquireTargetLock blocks until this process holds the lock for target, or the deadline
// fires. A timeout is reported in the sender's terms, because "lock timeout" tells a user
// nothing about what to do next.
func acquireTargetLock(target string, deadline <-chan struct{}) (*targetLock, error) {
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
	return &targetLock{held: held}, nil
}

func (l *targetLock) release() {
	if l == nil {
		return
	}
	l.held.Release()
}

// lockPath names the lock file for a target.
func lockPath(target string) (string, error) {
	return flock.PathFor(target)
}
