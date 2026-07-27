package messenger

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// fakeClaude is a minimal TUIProfile for testing.
// It delegates to the real ClaudeCode profile for parsing.
var fakeClaude profile.TUIProfile = &profile.ClaudeCode{}

// paneWithPrompt builds a fake capture-pane output with text in the prompt area.
func paneWithPrompt(userText string) string {
	prompt := "❯"
	if userText != "" {
		prompt = "❯ " + userText
	}
	return fmt.Sprintf(`Some output above
────────────────────────────────────────
%s
────────────────────────────────────────
5h:13%%(4h0m) wk:39%%(4h0m) | ctx:6%%`, prompt)
}

// --- VerifyInBuffer ---

func TestVerifyInBuffer_TrueWhenTextPresent(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("hello world"), nil
	}

	ok, err := VerifyInBuffer(capture, "hello world", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected VerifyInBuffer to return true when text is in prompt")
	}
}

func TestVerifyInBuffer_FalseWhenTextAbsent(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("something else"), nil
	}

	ok, err := VerifyInBuffer(capture, "hello world", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected VerifyInBuffer to return false when text is not in prompt")
	}
}

func TestVerifyInBuffer_ErrorOnCaptureFail(t *testing.T) {
	capture := func() (string, error) {
		return "", fmt.Errorf("tmux not running")
	}

	_, err := VerifyInBuffer(capture, "anything", fakeClaude)
	if err == nil {
		t.Error("expected error when capture fails")
	}
}

// --- VerifyDelivered ---

func TestVerifyDelivered_TrueWhenMessageDisappears(t *testing.T) {
	var calls atomic.Int32

	// First call: message still in prompt. Second call: prompt is empty.
	capture := func() (string, error) {
		n := calls.Add(1)
		if n == 1 {
			return paneWithPrompt("deploy the thing"), nil
		}
		return paneWithPrompt(""), nil
	}

	ok, err := VerifyDelivered(capture, "deploy the thing", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected VerifyDelivered to return true when message disappears")
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("expected 2 capture calls, got %d", n)
	}
}

func TestVerifyDelivered_FalseWhenMessagePersists(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("stuck message"), nil
	}

	ok, err := VerifyDelivered(capture, "stuck message", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected VerifyDelivered to return false when message persists")
	}
}

func TestVerifyDelivered_ErrorOnCaptureFail(t *testing.T) {
	capture := func() (string, error) {
		return "", fmt.Errorf("pane gone")
	}

	_, err := VerifyDelivered(capture, "anything", fakeClaude)
	if err == nil {
		t.Error("expected error when capture fails")
	}
}

// --- VerifyPasteInBuffer ---

func TestVerifyPasteInBuffer_TrueWhenPasteBlockPresent(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("[Pasted text #1]"), nil
	}

	ok, err := VerifyPasteInBuffer(capture, fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true when paste block is in prompt")
	}
}

func TestVerifyPasteInBuffer_FalseWhenNoPasteBlock(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("regular text"), nil
	}

	ok, err := VerifyPasteInBuffer(capture, fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected false when no paste block in prompt")
	}
}

func TestVerifyPasteInBuffer_MatchesHigherNumbers(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("[Pasted text #42]"), nil
	}

	ok, err := VerifyPasteInBuffer(capture, fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true for [Pasted text #42]")
	}
}

// --- VerifyPasteDelivered ---

func TestVerifyPasteDelivered_TrueWhenPasteBlockDisappears(t *testing.T) {
	var calls atomic.Int32

	capture := func() (string, error) {
		n := calls.Add(1)
		if n == 1 {
			return paneWithPrompt("[Pasted text #1]"), nil
		}
		return paneWithPrompt(""), nil
	}

	ok, err := VerifyPasteDelivered(capture, fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true when paste block disappears")
	}
}

func TestVerifyPasteDelivered_FalseWhenPasteBlockPersists(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("[Pasted text #1]"), nil
	}

	ok, err := VerifyPasteDelivered(capture, fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected false when paste block persists")
	}
}
