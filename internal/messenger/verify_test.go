package messenger

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

var (
	fakeClaude profile.TUIProfile = &profile.ClaudeCode{}
	fakeAgy    profile.TUIProfile = &profile.Agy{}
)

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

func agyPaneWithPrompt(body string) string {
	return fmt.Sprintf("────────────────────────────────────────\n> %s\n────────────────────────────────────────", body)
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

func TestVerifyInBuffer_TrueWhenClaudePasteChipPresent(t *testing.T) {
	for _, chip := range []string{"[Pasted text #1]", "[Pasted text #42]"} {
		capture := func() (string, error) {
			return paneWithPrompt(chip), nil
		}
		ok, err := VerifyInBuffer(capture, "the pasted message", fakeClaude)
		if err != nil {
			t.Fatalf("unexpected error for %s: %v", chip, err)
		}
		if !ok {
			t.Errorf("expected true for %s", chip)
		}
	}
}

func TestVerifyInBuffer_TolerantOfWrapping(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("a long handoff\n  instruction that\n  wrapped"), nil
	}

	ok, err := VerifyInBuffer(capture, "a long handoff instruction that wrapped", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true despite line wrapping")
	}
}

func TestVerifyInBuffer_AgyScrolledTallPrompt(t *testing.T) {
	capture := func() (string, error) {
		return agyPaneWithPrompt("↑ 10 more lines\n  line 11\n  line 12"), nil
	}

	ok, err := VerifyInBuffer(capture, "line 1\nline 2\nline 11\nline 12", fakeAgy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true when scrolled agy prompt shows the message tail")
	}
}

func TestVerifyInBuffer_AgyPasteChip(t *testing.T) {
	for _, chip := range []string{"[Pasted text #1 +18 lines]", "[Pasted text #2 1200 chars]"} {
		capture := func() (string, error) {
			return agyPaneWithPrompt(chip), nil
		}
		ok, err := VerifyInBuffer(capture, "a long multi-line\norchestrator message", fakeAgy)
		if err != nil {
			t.Fatalf("unexpected error for %s: %v", chip, err)
		}
		if !ok {
			t.Errorf("expected VerifyInBuffer true for agy chip %s", chip)
		}
	}
}

func TestVerifyDelivered_AgyPasteChip(t *testing.T) {
	var calls atomic.Int32
	capture := func() (string, error) {
		if calls.Add(1) == 1 {
			return agyPaneWithPrompt("[Pasted text #1 +18 lines]"), nil
		}
		return agyPaneWithPrompt(""), nil
	}
	ok, err := VerifyDelivered(capture, "a long multi-line\norchestrator message", fakeAgy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected VerifyDelivered true after agy paste chip disappears")
	}
}

// --- VerifyDelivered ---

func TestVerifyDelivered_TrueWhenMessageDisappears(t *testing.T) {
	var calls atomic.Int32
	capture := func() (string, error) {
		if calls.Add(1) == 1 {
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

func TestVerifyDelivered_TrueWhenPasteChipDisappears(t *testing.T) {
	var calls atomic.Int32
	capture := func() (string, error) {
		if calls.Add(1) == 1 {
			return paneWithPrompt("[Pasted text #1]"), nil
		}
		return paneWithPrompt(""), nil
	}

	ok, err := VerifyDelivered(capture, "the pasted message", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("expected true when paste block disappears")
	}
}

func TestVerifyDelivered_FalseWhenPasteChipPersists(t *testing.T) {
	capture := func() (string, error) {
		return paneWithPrompt("[Pasted text #1]"), nil
	}

	ok, err := VerifyDelivered(capture, "the pasted message", fakeClaude)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("expected false when paste block persists")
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
