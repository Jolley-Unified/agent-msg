package profile

import (
	"regexp"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// ClaudeCode implements TUIProfile for Claude Code CLI.
type ClaudeCode struct{}

var (
	// separatorPattern matches horizontal line separators in CC's TUI.
	// Very lenient: any line that is predominantly box-drawing dashes.
	// We anchor on the stats line first, so positional filtering prevents false positives.
	separatorPattern = regexp.MustCompile(`─{2,}`)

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

// findStatsLine returns the index of the usage stats line (the reliable anchor).
// Pattern: "Xh:Y%(..." which is unique to CC and width-independent.
func findStatsLine(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if usageStatsPattern.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

// isSeparator checks if a line looks like a CC separator (starts with dashes).
func isSeparator(line string) bool {
	return separatorPattern.MatchString(strings.TrimSpace(line))
}

// extractPromptArea finds the prompt text by anchoring on the stats line,
// then looking for the two separator lines above it.
func extractPromptArea(output string) string {
	lines := strings.Split(output, "\n")
	statsIdx := findStatsLine(lines)
	if statsIdx < 0 {
		return ""
	}

	// Bottom separator is the nearest separator above the stats line
	bottomSep := -1
	for i := statsIdx - 1; i >= 0; i-- {
		if isSeparator(lines[i]) {
			bottomSep = i
			break
		}
	}
	if bottomSep < 1 {
		return ""
	}

	// Top separator is the nearest separator above the bottom one
	topSep := -1
	for i := bottomSep - 1; i >= 0; i-- {
		if isSeparator(lines[i]) {
			topSep = i
			break
		}
	}
	if topSep < 0 || bottomSep-topSep <= 1 {
		return ""
	}

	return strings.Join(lines[topSep+1:bottomSep], "\n")
}

// extractStatusLine returns the lines from the stats line downward.
func extractStatusLine(output string) string {
	lines := strings.Split(output, "\n")
	statsIdx := findStatsLine(lines)
	if statsIdx < 0 {
		return ""
	}
	return strings.Join(lines[statsIdx:], "\n")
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
