package messenger

import (
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// keyProfile is a TUIProfile with Claude Code's key bindings and an identity prompt
// parser, so a capture *is* the prompt content.
type keyProfile struct{ mockProfile }

func (k *keyProfile) ClearInputKeys() []string { return []string{tmux.KeyClearLine} }
func (k *keyProfile) SubmitKeys() []string     { return []string{tmux.KeyEnter} }

// recordingExecutor stands in for tmux and remembers every key it was asked to send.
type recordingExecutor struct{ calls [][]string }

func (r *recordingExecutor) Run(args ...string) (string, error) {
	r.calls = append(r.calls, args)
	return "", nil
}

// count returns how many recorded calls end with the given key or literal text.
func (r *recordingExecutor) count(last string) int {
	n := 0
	for _, call := range r.calls {
		if len(call) > 0 && call[len(call)-1] == last {
			n++
		}
	}
	return n
}

// fastSend shrinks every delay in the inject path so a test runs in milliseconds.
func fastSend(t *testing.T) {
	t.Helper()
	prevSettle, prevAttempts, prevInterval := clearSettleDelay, bufferVerifyAttempts, bufferVerifyInterval
	clearSettleDelay, bufferVerifyAttempts, bufferVerifyInterval = time.Millisecond, 2, time.Millisecond
	t.Cleanup(func() {
		clearSettleDelay, bufferVerifyAttempts, bufferVerifyInterval = prevSettle, prevAttempts, prevInterval
	})
}

func newInjectContext(t *testing.T, message string, captures []string) (*sendContext, *recordingExecutor) {
	t.Helper()
	fastSend(t)
	exec := &recordingExecutor{}
	prev := tmux.DefaultExecutor
	tmux.DefaultExecutor = exec
	t.Cleanup(func() { tmux.DefaultExecutor = prev })
	sc := &sendContext{
		opts:        SendOptions{Target: "t:0.0", Message: message, Raw: true},
		prof:        &keyProfile{},
		captureFunc: sequenceCapture(captures),
		result:      &SendResult{MessageSent: message},
	}
	return sc, exec
}

// --- clearUntilEmpty ---

func TestClearUntilEmpty_PressesOncePerLineLeft(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"line1\nline2", "line1", ""})

	remaining, cleared, err := sc.clearUntilEmpty("line1\nline2\nline3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining != "" {
		t.Errorf("got cleared=%v remaining=%q, want cleared with nothing left", cleared, remaining)
	}
	if got := exec.count(tmux.KeyClearLine); got != 3 {
		t.Errorf("pressed clear %d times, want 3 (one per line)", got)
	}
}

func TestClearUntilEmpty_StopsWhenAPressChangesNothing(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"suggested next message", "suggested next message"})

	remaining, cleared, err := sc.clearUntilEmpty("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining != "suggested next message" {
		t.Errorf("got cleared=%v remaining=%q, want cleared with the rendered text reported", cleared, remaining)
	}
	if got := exec.count(tmux.KeyClearLine); got != 2 {
		t.Errorf("pressed clear %d times, want 2 (the second proved nothing changes)", got)
	}
}

func TestClearUntilEmpty_FirstPressUnchangedFromBeforeIsClear(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"suggested next message"})

	remaining, cleared, err := sc.clearUntilEmpty("suggested next message")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining != "suggested next message" {
		t.Errorf("got cleared=%v remaining=%q, want cleared on the first press", cleared, remaining)
	}
	if got := exec.count(tmux.KeyClearLine); got != 1 {
		t.Errorf("pressed clear %d times, want 1", got)
	}
}

func TestClearUntilEmpty_CapsPressesOnAPromptThatKeepsChanging(t *testing.T) {
	var n int64
	sc, exec := newInjectContext(t, "", nil)
	sc.captureFunc = func() (string, error) {
		return "frame " + strconv.FormatInt(atomic.AddInt64(&n, 1), 10), nil
	}

	_, cleared, err := sc.clearUntilEmpty("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleared {
		t.Error("reported clear while every press produced a new frame")
	}
	if got := exec.count(tmux.KeyClearLine); got != maxClearPresses {
		t.Errorf("pressed clear %d times, want the cap of %d", got, maxClearPresses)
	}
}

// --- clearInput ---

func TestClearInput_ClearsAWrappedPromptAndKeepsItForRestore(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"line2", ""})
	sc.result.SavedPrompt = "line1\nline2"

	if err := sc.clearInput(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sc.result.SavedPrompt != "line1\nline2" {
		t.Errorf("saved prompt became %q, want the user's text kept for restore", sc.result.SavedPrompt)
	}
	if got := exec.count(tmux.KeyClearLine); got != 2 {
		t.Errorf("pressed clear %d times, want 2", got)
	}
}

func TestClearInput_RenderedTextIsNotRestored(t *testing.T) {
	sc, _ := newInjectContext(t, "", []string{"suggested next message"})
	sc.result.SavedPrompt = "suggested next message"

	if err := sc.clearInput(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sc.result.SavedPrompt != "" {
		t.Errorf("saved prompt is %q, want it dropped: a clear that changed nothing was never input", sc.result.SavedPrompt)
	}
}

// --- injectAndVerify ---

func TestInjectAndVerify_TypesAgainWhenTheTextNeverShows(t *testing.T) {
	// First attempt: two captures without the text. Clear: empty. Second attempt: the
	// text is there, Enter, and the next capture shows it gone.
	sc, exec := newInjectContext(t, "hello", []string{"", "", "", "hello", ""})

	if err := sc.injectAndVerify(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := exec.count("hello"); got != 2 {
		t.Errorf("typed the message %d times, want 2", got)
	}
	if got := exec.count(tmux.KeyEnter); got != 1 {
		t.Errorf("pressed Enter %d times, want exactly 1", got)
	}
	if got := exec.count(tmux.KeyClearLine); got != 1 {
		t.Errorf("pressed clear %d times, want 1 between the attempts", got)
	}
}

func TestInjectAndVerify_GivesUpWithAnEmptyBufferAfterTheSecondMiss(t *testing.T) {
	sc, exec := newInjectContext(t, "hello", []string{""})
	sc.result.SavedPrompt = "what the user had typed"

	err := sc.injectAndVerify()
	if !errors.Is(err, errNotInBuffer) {
		t.Fatalf("got %v, want errNotInBuffer", err)
	}
	if got := exec.count("hello"); got != 2 {
		t.Errorf("typed the message %d times, want 2", got)
	}
	if got := exec.count(tmux.KeyEnter); got != 0 {
		t.Errorf("pressed Enter %d times, want none: nothing verified", got)
	}
	if got := exec.count(tmux.KeyClearLine); got != 3 {
		t.Errorf("pressed clear %d times, want 3 (the saved prompt, between attempts, on the way out)", got)
	}
	if sc.result.SavedPrompt != "" {
		t.Errorf("saved prompt is %q, want nothing restored onto an abandoned buffer", sc.result.SavedPrompt)
	}
}

func TestInjectAndVerify_DoesNotTypeAgainAfterEnter(t *testing.T) {
	// In buffer at once; still there through every delivery poll; cleared on the way out.
	sc, exec := newInjectContext(t, "hello", []string{"hello", "hello", "hello", "hello", ""})

	err := sc.injectAndVerify()
	if err == nil || !strings.Contains(err.Error(), "may not have been delivered") {
		t.Fatalf("got %v, want the delivery failure", err)
	}
	if got := exec.count("hello"); got != 1 {
		t.Errorf("typed the message %d times, want 1: a message that may have gone is never sent twice", got)
	}
	if got := exec.count(tmux.KeyEnter); got != 1 {
		t.Errorf("pressed Enter %d times, want 1", got)
	}
	if got := exec.count(tmux.KeyClearLine); got != 1 {
		t.Errorf("pressed clear %d times, want 1 on the way out", got)
	}
}
