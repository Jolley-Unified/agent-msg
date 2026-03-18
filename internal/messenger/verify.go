package messenger

import (
	"fmt"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// CaptureFunc captures the current pane content. Extracted as a function type
// so tests can inject fake captures without needing a real tmux session.
type CaptureFunc func() (string, error)

// VerifyInBuffer checks that expectedText is present in the TUI's prompt area.
// Call this after typing but before submitting to confirm the text arrived.
func VerifyInBuffer(capture CaptureFunc, expectedText string, p profile.TUIProfile) (bool, error) {
	content, err := capture()
	if err != nil {
		return false, fmt.Errorf("verify in buffer: %w", err)
	}
	promptContent := p.ParsePromptContent(content)
	return strings.Contains(promptContent, expectedText), nil
}

// VerifyDelivered polls the pane to confirm the injected message has been
// consumed by the TUI (i.e., it is no longer present in the prompt area).
// Polls up to 3 times at 500ms intervals.
func VerifyDelivered(capture CaptureFunc, messageText string, p profile.TUIProfile) (bool, error) {
	const (
		maxAttempts = 3
		pollInterval = 500 * time.Millisecond
	)

	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			time.Sleep(pollInterval)
		}
		content, err := capture()
		if err != nil {
			return false, fmt.Errorf("verify delivered (attempt %d): %w", i+1, err)
		}
		promptContent := p.ParsePromptContent(content)
		if !strings.Contains(promptContent, messageText) {
			return true, nil
		}
	}
	return false, nil
}
