package messenger

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// mockProfile implements profile.TUIProfile for testing.
type mockProfile struct{}

func (m *mockProfile) Name() string                             { return "mock" }
func (m *mockProfile) DetectTUI(_ string) bool                  { return true }
func (m *mockProfile) DetectState(_ string) profile.State       { return profile.StateIdle }
func (m *mockProfile) ParsePromptContent(capture string) string { return capture }
func (m *mockProfile) ClearInputKeys() []string                 { return nil }
func (m *mockProfile) SubmitKeys() []string                     { return nil }

// sequenceCapture returns a CaptureFunc that returns successive values from
// the provided slice. After the slice is exhausted it repeats the last value.
func sequenceCapture(values []string) CaptureFunc {
	var idx int64
	return func() (string, error) {
		i := int(atomic.AddInt64(&idx, 1) - 1)
		if i >= len(values) {
			i = len(values) - 1
		}
		return values[i], nil
	}
}

func TestDetectTyping_ChangingContent(t *testing.T) {
	capture := sequenceCapture([]string{"hello", "hello wo"})
	typing, err := DetectTyping(capture, &mockProfile{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !typing {
		t.Error("expected typing=true when content changes between captures")
	}
}

func TestDetectTyping_StableContent(t *testing.T) {
	capture := sequenceCapture([]string{"hello", "hello"})
	typing, err := DetectTyping(capture, &mockProfile{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if typing {
		t.Error("expected typing=false when content is stable")
	}
}

func TestDetectTyping_CaptureError(t *testing.T) {
	called := false
	capture := func() (string, error) {
		if !called {
			called = true
			return "", errors.New("tmux failed")
		}
		return "ok", nil
	}
	_, err := DetectTyping(capture, &mockProfile{})
	if err == nil {
		t.Error("expected error from failed capture")
	}
}

func TestWaitForLull_ImmediateStability(t *testing.T) {
	// Content never changes — should return after threshold elapses.
	capture := sequenceCapture([]string{"stable"})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	start := time.Now()
	err := WaitForLull(ctx, capture, &mockProfile{}, 300*time.Millisecond)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should complete around 400ms (200ms poll + 300ms threshold, but first
	// tick fires at 200ms and stability is already 200ms, second tick at 400ms
	// gives >=300ms of stability).
	if elapsed > 1*time.Second {
		t.Errorf("took too long: %v", elapsed)
	}
}

func TestWaitForLull_WaitsForStability(t *testing.T) {
	// Content changes for the first 3 captures, then stabilizes.
	capture := sequenceCapture([]string{"a", "b", "c", "settled", "settled", "settled", "settled", "settled"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := WaitForLull(ctx, capture, &mockProfile{}, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitForLull_ContextTimeout(t *testing.T) {
	// Content always changes — should hit timeout.
	var counter int64
	capture := func() (string, error) {
		v := atomic.AddInt64(&counter, 1)
		return string(rune('a' + v%26)), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := WaitForLull(ctx, capture, &mockProfile{}, 2*time.Second)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected DeadlineExceeded, got: %v", err)
	}
}
