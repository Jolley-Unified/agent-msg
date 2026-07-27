package messenger

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockPollInterval is how often a blocked sender retries the lock.
const lockPollInterval = 200 * time.Millisecond

// targetLock serializes sends to one pane.
//
// Injecting is a read-modify-write on a shared mutable thing — the prompt buffer — spread
// over several hundred milliseconds of clear, type, verify, submit, restore. Two senders
// interleaving there do real damage: one clears the buffer the other just filled, and the
// clear keystroke lands as an interrupt on whatever turn is running. Nothing about that
// is theoretical; it is what happens when a Stop hook and a PostCompact hook both wait for
// the same pane to go idle and then wake up together.
type targetLock struct {
	file *os.File
}

// acquireTargetLock blocks until this process holds the lock for target, or ctx expires.
//
// The lock is an flock on a file named for the target, so it is held by the kernel against
// the open descriptor: a sender that crashes mid-send releases it on exit rather than
// leaving a stale lockfile that blocks the pane forever.
func acquireTargetLock(target string, deadline <-chan struct{}) (*targetLock, error) {
	path, err := lockPath(target)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock for %s: %w", target, err)
	}

	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &targetLock{file: file}, nil
		}
		if err != syscall.EWOULDBLOCK {
			file.Close()
			return nil, fmt.Errorf("lock %s: %w", target, err)
		}

		select {
		case <-deadline:
			file.Close()
			return nil, fmt.Errorf("timed out waiting for another agent-msg to finish sending to %s", target)
		case <-time.After(lockPollInterval):
		}
	}
}

func (l *targetLock) release() {
	if l == nil || l.file == nil {
		return
	}
	syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	l.file.Close()
}

// lockPath names the lock file for a target. The name is hashed because a tmux target
// contains characters that are awkward in a filename, and the mapping only has to be
// stable and collision-free, not readable.
func lockPath(target string) (string, error) {
	dir := filepath.Join(os.TempDir(), "agent-msg-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create lock dir: %w", err)
	}
	sum := sha256.Sum256([]byte(target))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".lock"), nil
}
