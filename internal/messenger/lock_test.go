package messenger

import (
	"sync"
	"testing"
	"time"
)

// TestTargetLockIsExclusive pins the property the lock exists for: while one sender holds
// a pane, a second cannot start injecting into it.
func TestTargetLockIsExclusive(t *testing.T) {
	const target = "test-session:0.0"
	never := make(chan struct{})

	first, err := AcquireTargetLock(target, never)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	// A short deadline stands in for a second sender that is not prepared to wait.
	deadline := make(chan struct{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(deadline)
	}()

	if _, err := AcquireTargetLock(target, deadline); err == nil {
		t.Fatal("second acquire succeeded while the lock was held; sends can interleave")
	}

	first.Release()

	third, err := AcquireTargetLock(target, never)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	third.Release()
}

// TestTargetLockIsPerTarget checks the lock does not serialize unrelated panes — a busy
// conversation in one session must not stall messages to another.
func TestTargetLockIsPerTarget(t *testing.T) {
	never := make(chan struct{})

	a, err := AcquireTargetLock("session-a:0.0", never)
	if err != nil {
		t.Fatalf("acquire a: %v", err)
	}
	defer a.Release()

	deadline := make(chan struct{})
	go func() {
		time.Sleep(500 * time.Millisecond)
		close(deadline)
	}()

	b, err := AcquireTargetLock("session-b:0.0", deadline)
	if err != nil {
		t.Fatalf("a lock on one pane blocked a different pane: %v", err)
	}
	b.Release()
}

// TestTargetLockSerializesContenders runs real contention: several goroutines take the
// same lock and record whether they ever overlap inside the critical section.
func TestTargetLockSerializesContenders(t *testing.T) {
	const (
		target     = "contended:0.0"
		contenders = 6
		holdApprox = 5 * time.Millisecond
	)
	never := make(chan struct{})

	var (
		mu      sync.Mutex
		inside  int
		overlap bool
		wg      sync.WaitGroup
	)

	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lock, err := AcquireTargetLock(target, never)
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			defer lock.Release()

			mu.Lock()
			inside++
			if inside > 1 {
				overlap = true
			}
			mu.Unlock()

			time.Sleep(holdApprox)

			mu.Lock()
			inside--
			mu.Unlock()
		}()
	}
	wg.Wait()

	if overlap {
		t.Error("two senders were inside the critical section at once")
	}
}
