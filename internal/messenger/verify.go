package messenger

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// pastedTextPattern matches Claude Code's paste block indicator.
var pastedTextPattern = regexp.MustCompile(`\[Pasted text #\d+\]`)

// CaptureFunc captures the current pane content. Extracted as a function type
// so tests can inject fake captures without needing a real tmux session.
type CaptureFunc func() (string, error)

// VerifyInBuffer checks that expectedText is present in the TUI's prompt area.
// Call this after typing but before submitting to confirm the text arrived.
// Uses normalized whitespace comparison since terminal line wrapping introduces
// line breaks that differ from the original text.
func VerifyInBuffer(capture CaptureFunc, expectedText string, p profile.TUIProfile) (bool, error) {
	content, err := capture()
	if err != nil {
		return false, fmt.Errorf("verify in buffer: %w", err)
	}
	promptContent := normalizeWhitespace(p.ParsePromptContent(content))
	expected := normalizeWhitespace(expectedText)
	return strings.Contains(promptContent, expected), nil
}

// normalizeWhitespace collapses all runs of whitespace (including newlines) into single spaces.
func normalizeWhitespace(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

// VerifyPasteInBuffer checks that a pasted message has arrived in the prompt area.
//
// Claude Code renders a paste one of two ways — collapsed to a "[Pasted text #N]" chip,
// or expanded inline — and which one depends on the content, not on anything the caller
// controls. Accepting only the chip means a paste that rendered inline reads as a failed
// injection, and the send aborts having already put the text in someone's prompt.
func VerifyPasteInBuffer(capture CaptureFunc, expectedText string, p profile.TUIProfile) (bool, error) {
	content, err := capture()
	if err != nil {
		return false, fmt.Errorf("verify paste in buffer: %w", err)
	}
	promptContent := p.ParsePromptContent(content)
	if pastedTextPattern.MatchString(promptContent) {
		return true, nil
	}
	return strings.Contains(normalizeWhitespace(promptContent), normalizeWhitespace(expectedText)), nil
}

// VerifyPasteDelivered polls the pane to confirm a pasted message has been consumed by
// the TUI — neither the paste chip nor the text itself still sitting in the prompt.
func VerifyPasteDelivered(capture CaptureFunc, expectedText string, p profile.TUIProfile) (bool, error) {
	const (
		maxAttempts  = 3
		pollInterval = 500 * time.Millisecond
	)

	expected := normalizeWhitespace(expectedText)
	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			time.Sleep(pollInterval)
		}
		content, err := capture()
		if err != nil {
			return false, fmt.Errorf("verify paste delivered (attempt %d): %w", i+1, err)
		}
		promptContent := p.ParsePromptContent(content)
		if !pastedTextPattern.MatchString(promptContent) &&
			!strings.Contains(normalizeWhitespace(promptContent), expected) {
			return true, nil
		}
	}
	return false, nil
}

// VerifyDelivered polls the pane to confirm the injected message has been
// consumed by the TUI (i.e., it is no longer present in the prompt area).
// Polls up to 3 times at 500ms intervals.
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
		promptContent := normalizeWhitespace(p.ParsePromptContent(content))
		normalized := normalizeWhitespace(messageText)
		if !strings.Contains(promptContent, normalized) {
			return true, nil
		}
	}
	return false, nil
}
