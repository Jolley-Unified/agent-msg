package messenger

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// keyProfile is a TUIProfile with Claude Code's key bindings and an identity prompt
// parser, so a capture *is* the prompt content.
type keyProfile struct{ mockProfile }

func (k *keyProfile) ClearInputKeys() []string { return []string{tmux.KeyClearLine} }
func (k *keyProfile) SubmitKeys() []string     { return []string{tmux.KeyEnter} }

// recordingExecutor stands in for tmux and remembers every call it was asked to run.
type recordingExecutor struct{ calls [][]string }

func (r *recordingExecutor) Run(args ...string) (string, error) {
	r.calls = append(r.calls, args)
	return "", nil
}

func (r *recordingExecutor) count(last string) int {
	n := 0
	for _, call := range r.calls {
		if len(call) > 0 && call[len(call)-1] == last {
			n++
		}
	}
	return n
}

func (r *recordingExecutor) hasCall(prefix string, flag string) bool {
	for _, call := range r.calls {
		if len(call) > 0 && call[0] == prefix && (flag == "" || slices.Contains(call, flag)) {
			return true
		}
	}
	return false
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
	return newInjectContextWithProfile(t, &keyProfile{}, message, captures)
}

func newInjectContextWithProfile(t *testing.T, prof profile.TUIProfile, message string, captures []string) (*sendContext, *recordingExecutor) {
	t.Helper()
	fastSend(t)
	exec := &recordingExecutor{}
	prev := tmux.DefaultExecutor
	tmux.DefaultExecutor = exec
	t.Cleanup(func() { tmux.DefaultExecutor = prev })
	sc := &sendContext{
		opts:        SendOptions{Target: "t:0.0", Message: message, Raw: true},
		ctx:         context.Background(),
		prof:        prof,
		captureFunc: sequenceCapture(captures),
		result:      &SendResult{MessageSent: message},
	}
	return sc, exec
}

// --- clearUntilEmpty ---

func TestClearUntilEmpty_PressesOncePerLineLeft(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"line1\nline2", "line1", ""})
	before := profile.Observation{Prompt: "line1\nline2\nline3"}

	remaining, cleared, err := sc.clearUntilEmpty(&before)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining.Prompt != "" {
		t.Errorf("got cleared=%v remaining=%q, want cleared with nothing left", cleared, remaining.Prompt)
	}
	if got := exec.count(tmux.KeyClearLine); got != 3 {
		t.Errorf("pressed clear %d times, want 3 (one per line)", got)
	}
}

func TestClearUntilEmpty_StopsWhenAPressChangesNothing(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"suggested next message", "suggested next message"})

	remaining, cleared, err := sc.clearUntilEmpty(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining.Prompt != "suggested next message" {
		t.Errorf("got cleared=%v remaining=%q, want cleared with the rendered text reported", cleared, remaining.Prompt)
	}
	if got := exec.count(tmux.KeyClearLine); got != 2 {
		t.Errorf("pressed clear %d times, want 2 (the second proved nothing changes)", got)
	}
}

func TestClearUntilEmpty_FirstPressUnchangedFromBeforeIsClear(t *testing.T) {
	sc, exec := newInjectContext(t, "", []string{"suggested next message"})
	before := profile.Observation{Prompt: "suggested next message"}

	remaining, cleared, err := sc.clearUntilEmpty(&before)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining.Prompt != "suggested next message" {
		t.Errorf("got cleared=%v remaining=%q, want cleared on the first press", cleared, remaining.Prompt)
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

	_, cleared, err := sc.clearUntilEmpty(nil)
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

// In agy, clearing a multi-line draft can remove a blank row while keeping the trimmed
// Prompt text equal across two consecutive captures. clearUntilEmpty must keep clearing
// until the buffer is actually empty.
func TestClearUntilEmpty_AgyKeepsClearingAcrossBlankRows(t *testing.T) {
	frame := func(body string) string {
		return "────────────────────────────────────────\n" + body + "\n────────────────────────────────────────"
	}
	beforeFrame := frame("> line1\n  \n  line2")
	agyProf := &profile.Agy{}
	beforeObs, _ := agyProf.Observe(beforeFrame)

	captures := []string{
		frame("> line1\n  \n  "), // trimmed Prompt is "line1", box height 3
		frame("> line1"),         // trimmed Prompt is STILL "line1", box height 1
		frame(">"),               // empty
	}
	sc, _ := newInjectContextWithProfile(t, agyProf, "", captures)

	remaining, cleared, err := sc.clearUntilEmpty(&beforeObs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cleared || remaining.Prompt != "" {
		t.Errorf("got cleared=%v remaining=%q, want cleared empty buffer", cleared, remaining.Prompt)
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

// --- writeText / restorePrompt ---

func TestAgyUsesBracketedPasteForMultilineAndLongSendsAndRestores(t *testing.T) {
	longMulti := strings.Repeat("x", 600) + "\nsecond line"
	sc, exec := newInjectContextWithProfile(t, &profile.Agy{}, longMulti, nil)
	if err := sc.typeMessage(); err != nil {
		t.Fatalf("typeMessage failed: %v", err)
	}
	if !exec.hasCall("paste-buffer", "-p") {
		t.Fatalf("expected bracketed paste (-p) for long multi-line agy send, calls=%v", exec.calls)
	}

	exec.calls = nil
	sc.result.SavedPrompt = "draft line 1\ndraft line 2"
	if err := sc.restorePrompt(); err != nil {
		t.Fatalf("restorePrompt failed: %v", err)
	}
	if !exec.hasCall("paste-buffer", "-p") {
		t.Fatalf("expected bracketed paste (-p) when restoring multi-line agy draft, calls=%v", exec.calls)
	}
}

// --- waitForReady (--force on processing vs refusal on dialog) ---

func TestWaitForReady_ForceAllowsProcessingOnAgyButStillRefusesDialogs(t *testing.T) {
	processingFrame := "⣷  Running command... 2s\n────────────────────────────────────────\n>\n────────────────────────────────────────"
	sc, _ := newInjectContextWithProfile(t, &profile.Agy{}, "hello", []string{processingFrame})
	sc.opts.Force = true

	state, _, err := sc.waitForReady()
	if err != nil {
		t.Fatalf("waitForReady(--force) on processing agy pane returned error: %v", err)
	}
	if state != profile.StateProcessing {
		t.Errorf("state = %v, want processing", state)
	}

	approvalFrame := "Command\n────────────────────────────────────────\nRun this command?\n> 1. Yes, run command\n  ↑/↓ Navigate · tab Amend"
	scApproval, _ := newInjectContextWithProfile(t, &profile.Agy{}, "hello", []string{approvalFrame})
	scApproval.opts.Force = true

	if _, _, err := scApproval.waitForReady(); err == nil {
		t.Fatal("waitForReady(--force) on approval prompt must refuse")
	} else if outcomeOf(err) != OutcomeRefused {
		t.Errorf("outcome = %q, want %q (err=%v)", outcomeOf(err), OutcomeRefused, err)
	}
}

// --- injectAndVerify ---

func TestInjectAndVerify_TypesAgainWhenTheTextNeverShows(t *testing.T) {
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

func TestCodexDoesNotClearDraftOrChangedPane(t *testing.T) {
	for _, frame := range []string{
		"\n› user draft\n\n  GPT-6.3-Astra high · ~",
		"\n› [Pasted Content 2500 chars]\n\n  GPT-6.3-Astra high · ~",
		"Select Model and Effort\n› 1. GPT-6.3-Astra\n  enter select · esc back",
		"$ ",
	} {
		sc, exec := newInjectContextWithProfile(t, &profile.Codex{}, "hello", []string{frame})
		sc.opts.Force = true
		if err := sc.captureAndFormat(); err == nil || outcomeOf(err) != OutcomeRefused || len(exec.calls) != 0 {
			t.Fatalf("expected refusal with no keypresses, got %v %v", err, exec.calls)
		}
	}
}

func TestAgyInjectAndVerify_DeliversLongMultilinePasteChip(t *testing.T) {
	longMulti := strings.Repeat("line of text\n", 20)
	captures := []string{
		agyPaneWithPrompt("[Pasted text #1 +20 lines]"),
		agyPaneWithPrompt(""),
	}
	sc, exec := newInjectContextWithProfile(t, &profile.Agy{}, longMulti, captures)
	if err := sc.injectAndVerify(); err != nil {
		t.Fatalf("injectAndVerify failed on agy paste chip: %v", err)
	}
	if !exec.hasCall("paste-buffer", "-p") {
		t.Fatalf("expected bracketed paste (-p), calls=%v", exec.calls)
	}
	if got := exec.count(tmux.KeyEnter); got != 1 {
		t.Errorf("pressed Enter %d times, want 1", got)
	}
}

func TestAgyDoesNotClearExistingPasteChipDraft(t *testing.T) {
	frame := agyPaneWithPrompt("[Pasted text #1 +18 lines]")
	sc, exec := newInjectContextWithProfile(t, &profile.Agy{}, "hello", []string{frame})
	if err := sc.captureAndFormat(); err == nil || outcomeOf(err) != OutcomeRefused || len(exec.calls) != 0 {
		t.Fatalf("expected refusal with no keypresses on existing paste chip draft, got %v %v", err, exec.calls)
	}
}
