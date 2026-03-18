package profile

import (
	"regexp"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// ClaudeCode implements TUIProfile for Claude Code CLI.
type ClaudeCode struct{}

var (
	// separatorPattern matches the horizontal line separators in CC's TUI.
	// The pattern allows trailing text after the dashes because CC's autocomplete
	// ghost text can append to the separator line (e.g., "────── suggestion-text ──").
	separatorPattern = regexp.MustCompile(`^─{10,}`)

	// usageStatsPattern matches CC's usage stats line (e.g., "5h:13%(4h0m) wk:39%(4h0m) | ctx:6%")
	usageStatsPattern = regexp.MustCompile(`\d+h:\d+%\(`)

	// permissionPattern matches CC's permission mode indicator.
	permissionPattern = regexp.MustCompile(`⏵`)

	// promptPattern matches the CC prompt character.
	promptPattern = regexp.MustCompile(`^❯`)

	// approvalPattern matches tool/plan approval prompts.
	approvalPattern = regexp.MustCompile(`(?i)allow\s+\w+|\(y\)|\(n\)|approve|\byes\b.*\bno\b`)

	// activityPattern matches the running indicator on the status line.
	activityPattern = regexp.MustCompile(`·.*\(running\)`)

	// hintPattern matches CC UI hints that appear in the prompt area but aren't user input.
	// These are rendered as grey/dim text visually but have no ANSI color codes in the
	// terminal buffer, so we match by content. This is inherently brittle — if CC changes
	// its hint text, this needs updating. But capture-pane can't distinguish hint styling.
	hintPattern = regexp.MustCompile(`(?i)^(press up to edit|tip:|shift\+tab|try asking|use /|type /)`)
)

func (c *ClaudeCode) Name() string {
	return "claude-code"
}

// DetectTUI checks for CC-specific patterns: usage stats line or permission indicators.
func (c *ClaudeCode) DetectTUI(captureOutput string) bool {
	return usageStatsPattern.MatchString(captureOutput) || permissionPattern.MatchString(captureOutput)
}

// DetectState parses capture-pane output to determine the CC TUI state.
func (c *ClaudeCode) DetectState(captureOutput string) State {
	promptArea := extractPromptArea(captureOutput)
	statusLine := extractStatusLine(captureOutput)

	if isApprovalState(promptArea) {
		return StateApproval
	}
	if isProcessingState(statusLine) {
		return StateProcessing
	}
	if hasPromptContent(promptArea) {
		return StateTyping
	}
	if hasPromptIndicator(promptArea) {
		return StateIdle
	}
	return StateUnknown
}

// ParsePromptContent extracts user text from between the separator lines.
func (c *ClaudeCode) ParsePromptContent(captureOutput string) string {
	promptArea := extractPromptArea(captureOutput)
	return parseUserText(promptArea)
}

func (c *ClaudeCode) ClearInputKeys() []string {
	return []string{tmux.KeyEscape, tmux.KeyEscape}
}

func (c *ClaudeCode) SubmitKeys() []string {
	return []string{tmux.KeyEnter}
}

// findSeparatorIndices returns line indices of all separator lines in the output.
func findSeparatorIndices(lines []string) []int {
	var indices []int
	for i, line := range lines {
		if separatorPattern.MatchString(strings.TrimSpace(line)) {
			indices = append(indices, i)
		}
	}
	return indices
}

// extractPromptArea finds the text between the last two separator lines.
func extractPromptArea(output string) string {
	lines := strings.Split(output, "\n")
	seps := findSeparatorIndices(lines)
	if len(seps) < 2 {
		return ""
	}
	top := seps[len(seps)-2]
	bottom := seps[len(seps)-1]
	if bottom-top <= 1 {
		return ""
	}
	return strings.Join(lines[top+1:bottom], "\n")
}

// extractStatusLine returns the lines below the last separator (usage stats + permissions).
func extractStatusLine(output string) string {
	lines := strings.Split(output, "\n")
	seps := findSeparatorIndices(lines)
	if len(seps) == 0 {
		return ""
	}
	lastSep := seps[len(seps)-1]
	if lastSep >= len(lines)-1 {
		return ""
	}
	return strings.Join(lines[lastSep+1:], "\n")
}

// isApprovalState checks if the prompt area contains approval patterns.
func isApprovalState(promptArea string) bool {
	if promptArea == "" {
		return false
	}
	// If prompt indicator is present, it's not an approval state
	if promptPattern.MatchString(promptArea) {
		return false
	}
	return approvalPattern.MatchString(promptArea)
}

// isProcessingState checks the status line for activity indicators.
func isProcessingState(statusLine string) bool {
	return activityPattern.MatchString(statusLine)
}

// hasPromptIndicator checks if the prompt area contains the ❯ character.
func hasPromptIndicator(promptArea string) bool {
	return promptPattern.MatchString(strings.TrimSpace(promptArea))
}

// hasPromptContent checks if there's user text after the ❯ prompt.
func hasPromptContent(promptArea string) bool {
	text := parseUserText(promptArea)
	return text != ""
}

// parseUserText extracts user-typed text from the prompt area.
// Strips the ❯ prefix, filters out CC hint text, and trims whitespace.
func parseUserText(promptArea string) string {
	if promptArea == "" {
		return ""
	}
	lines := strings.Split(promptArea, "\n")
	var userLines []string
	foundPrompt := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !foundPrompt {
			if promptPattern.MatchString(trimmed) {
				foundPrompt = true
				after := strings.TrimLeft(trimmed, "❯")
				after = strings.TrimLeft(after, " \u00a0")
				if after != "" && !isHintText(after) {
					userLines = append(userLines, after)
				}
			}
			continue
		}
		if trimmed != "" {
			userLines = append(userLines, trimmed)
		}
	}
	return strings.Join(userLines, "\n")
}

// isHintText returns true if text matches a known CC UI hint pattern.
func isHintText(text string) bool {
	return hintPattern.MatchString(strings.TrimSpace(text))
}
