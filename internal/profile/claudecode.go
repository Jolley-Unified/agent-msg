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

	// usageStatsPattern matches CC's usage stats line (e.g., "5h:13%(4h0m) wk:39%(4h0m) | ctx:6%").
	//
	// The reset parenthetical is optional because the statusline drops it whenever the
	// reset time is unknown, rendering "5h:13%▲3" instead. Requiring it left the anchor
	// unfindable, and an unfindable anchor means no prompt area, which sends DetectState
	// to the whole-capture dialog patterns — the false-approval path.
	usageStatsPattern = regexp.MustCompile(`\d+h:\d+%`)

	// permissionPattern matches CC's permission mode indicator.
	permissionPattern = regexp.MustCompile(`⏵`)

	// promptPattern matches the CC prompt character.
	promptPattern = regexp.MustCompile(`^❯`)

	// approvalPattern matches tool/plan approval prompts.
	approvalPattern = regexp.MustCompile(`(?i)allow\s+\w+|\(y\)|\(n\)|approve|\byes\b.*\bno\b|do you want to proceed`)

	// modalPattern matches the footer hints Claude Code renders under any dialog that
	// owns the keyboard — approval prompts, question pickers, the rewind menu.
	//
	// Matching the footer rather than each dialog's body is deliberate: the set of
	// dialogs changes release to release, but they all end in a key-hint line. This is
	// the generic "something modal is up" signal, and it is the only signal available
	// for dialogs the session registry reports as idle (rewind is one).
	modalPattern = regexp.MustCompile(`(?i)(esc to cancel|enter to (select|confirm|continue)|to navigate|tab to (switch|amend)|esc to keep)`)

	// activityPattern matches Claude Code's working indicator, e.g.
	// "✽ Gesticulating… (31s · ↓ 813 tokens)" or "· Compacting conversation… (45s)".
	//
	// The elapsed-time parenthetical is what makes this specific: a finished turn
	// re-renders without it ("✻ Worked for 4s"), so a completed turn left in the
	// scrollback cannot be mistaken for a running one.
	activityPattern = regexp.MustCompile(`…\s*\(\d+s`)

	// interruptPattern matches the interrupt hint shown while a turn is in flight.
	interruptPattern = regexp.MustCompile(`(?i)esc to interrupt`)

	// hintPattern matches CC UI hints that appear in the prompt area but aren't user input.
	// These are rendered as grey/dim text visually but have no ANSI color codes in the
	// terminal buffer, so we match by content. This is inherently brittle — if CC changes
	// its hint text, this needs updating. But capture-pane can't distinguish hint styling.
	// "<no suggestion>" is the autocomplete overlay's placeholder. It sits where user
	// text would be, so without filtering it gets captured as the saved prompt and then
	// typed back into the pane during restore.
	hintPattern = regexp.MustCompile(`(?i)^(press up to edit|tip:|shift\+tab|try asking|use /|type /|<no suggestion>)`)
)

func (c *ClaudeCode) Name() string {
	return "claude-code"
}

// DetectTUI checks for CC-specific patterns.
//
// The stats line and the permission indicator both live on the status line, which any
// modal dialog replaces wholesale — so recognising a dialog's own chrome matters as much
// as recognising the resting UI. Without it, a session sitting on a question picker reads
// as "not Claude Code at all", and the caller never reaches the guard that would have
// refused to inject into it.
func (c *ClaudeCode) DetectTUI(captureOutput string) bool {
	return usageStatsPattern.MatchString(captureOutput) ||
		permissionPattern.MatchString(captureOutput) ||
		modalPattern.MatchString(captureOutput)
}

// DetectState parses capture-pane output to determine the CC TUI state.
//
// Order matters: the states that must never receive input are tested first, so an
// ambiguous capture degrades toward refusing to inject rather than toward injecting.
func (c *ClaudeCode) DetectState(captureOutput string) State {
	promptArea := extractPromptArea(captureOutput)

	// A dialog replaces the prompt area, so dialog states only count when it is absent —
	// the patterns scan the whole capture precisely because a dialog leaves no prompt
	// area to look in. With the prompt box still on screen, dialog-shaped text is
	// conversation: one pane spent six days refusing sends as "approval prompt open"
	// over prose ("Yes — … no …") that matched the approval pattern. Approval is tested
	// first so a dialog matching both patterns keeps the more specific label.
	if promptArea == "" {
		if approvalPattern.MatchString(captureOutput) {
			return StateApproval
		}
		if modalPattern.MatchString(captureOutput) {
			return StateModal
		}
	}
	if isProcessingState(captureOutput) {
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

// ClearInputKeys returns the keys that empty Claude Code's prompt buffer.
//
// C-u, not Escape. Escape is overloaded here and neither arity of it is safe: one Escape
// does not empty the buffer at all — the message then gets typed onto the end of whatever
// the user had written and submitted along with it — and a second Escape lands on a
// now-empty prompt, where Escape opens the rewind menu and wedges the pane in a modal.
// C-u just clears the line, with no modal behaviour to get wrong.
func (c *ClaudeCode) ClearInputKeys() []string {
	return []string{tmux.KeyClearLine}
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

// isProcessingState checks for activity indicators.
//
// Scans the whole capture rather than the status line: Claude Code renders its working
// indicator above the prompt separator, outside the status-line region entirely.
func isProcessingState(captureOutput string) bool {
	return activityPattern.MatchString(captureOutput) ||
		interruptPattern.MatchString(captureOutput)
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
