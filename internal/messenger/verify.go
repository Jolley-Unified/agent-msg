package messenger

import (
	"fmt"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// CaptureFunc captures the current pane content. Extracted as a function type
// so tests can inject fake captures without needing a real tmux session.
type CaptureFunc func() (string, error)

// VerifyInBuffer checks whether expectedText is currently in the TUI's prompt buffer.
// Call this after injecting text and before submitting to confirm the text arrived.
func VerifyInBuffer(capture CaptureFunc, expectedText string, p profile.TUIProfile) (bool, error) {
	content, err := capture()
	if err != nil {
		return false, fmt.Errorf("verify in buffer: %w", err)
	}
	obs, _ := p.Observe(content)
	return obs.Contains(expectedText), nil
}

// VerifyDelivered polls the pane to confirm the injected message left the prompt buffer
// (consumed by the TUI). Polls up to 3 times at 500ms intervals.
func VerifyDelivered(capture CaptureFunc, messageText string, p profile.TUIProfile) (bool, error) {
	const (
		maxAttempts  = 3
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
		obs, _ := p.Observe(content)
		if !obs.Contains(messageText) {
			return true, nil
		}
	}
	return false, nil
}
