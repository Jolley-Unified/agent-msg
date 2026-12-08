package profile

import (
	"regexp"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// ClaudeCode implements TUIProfile for Claude Code CLI.
type ClaudeCode struct{}

var (
	// separatorPattern matches horizontal line separators in Claude Code's TUI.
	// Anchored on the stats line first, so positional filtering prevents false matches.
	separatorPattern = regexp.MustCompile(`─{2,}`)

	// usageStatsPattern matches Claude Code's usage stats line (for example "5h:13%(4h0m) | ctx:6%").
	//
	// The reset parenthetical is optional because statusline.sh omits it when the reset
	// time is unknown, rendering "5h:13%▲3". Requiring it left the prompt anchor missing.
	usageStatsPattern = regexp.MustCompile(`\d+h:\d+%`)

	// permissionPattern matches Claude Code's permission mode indicator.
	permissionPattern = regexp.MustCompile(`⏵`)

	// promptPattern matches Claude Code's prompt character.
	promptPattern = regexp.MustCompile(`^❯`)

	// claudePasteChipPattern matches Claude Code's collapsed paste indicator.
	claudePasteChipPattern = regexp.MustCompile(`\[Pasted text #\d+\]`)

	// approvalPattern matches tool/plan approval wording inside a dialog region.
	approvalPattern = regexp.MustCompile(`(?i)allow\s+\w+|\(y\)|\(n\)|approve|\byes\b.*\bno\b|do you want to proceed`)

	// modalPattern matches the key-hint footer Claude Code renders under any dialog
	// that owns the keyboard (approval gates, question pickers, rewind menu).
	// Checked only in bottom chrome so scrollback prose and other TUIs' tip lines
	// (such as agy's "press tab to amend") cannot match.
	modalPattern = regexp.MustCompile(`(?i)(esc to cancel|enter to (select|confirm|continue)|to navigate|tab to (switch|amend)|esc to keep)`)

	// activityPattern matches Claude Code's working indicator, e.g.
	// "✽ Gesticulating… (31s · ↓ 813 tokens)" or "· Compacting conversation… (45s)".
	// The elapsed-time parenthetical excludes finished turns ("✻ Worked for 4s").
	activityPattern = regexp.MustCompile(`…\s*\(\d+s`)

	// interruptPattern matches the interrupt hint shown while a turn is in flight.
	interruptPattern = regexp.MustCompile(`(?i)esc to interrupt`)

	// hintPattern matches Claude Code ghost hints rendered inside an empty prompt box.
	hintPattern = regexp.MustCompile(`(?i)^(press up to edit|tip:|shift\+tab|try asking|use /|type /|<no suggestion>)`)
)

func (c *ClaudeCode) Name() string {
	return "claude-code"
}

// Observe parses one captured frame for Claude Code.
//
// Chrome checks stay inside the bottom region below the last full-width rule so
// conversation scrollback (or another TUI's tip line above its prompt box) cannot
// claim a pane as Claude Code.
func (c *ClaudeCode) Observe(captureOutput string) (Observation, bool) {
	lines := splitLines(captureOutput)
	if len(lines) == 0 {
		return Observation{}, false
	}

	chromeLines := bottomChrome(lines, 10)
	chrome := strings.Join(chromeLines, "\n")
	chromeTail := strings.Join(tailNonEmpty(chromeLines, 4), "\n")

	if !usageStatsPattern.MatchString(chromeTail) &&
		!permissionPattern.MatchString(chromeTail) &&
		!modalPattern.MatchString(chromeTail) {
		return Observation{}, false
	}

	promptArea := extractPromptArea(captureOutput)
	userText := parseUserText(promptArea)
	pasteChip := claudePasteChipPattern.MatchString(userText)

	// A dialog replaces the prompt box, so dialog states apply only when no prompt
	// box is present. Testing dialogs only against the bottom chrome keeps
	// conversation prose above the prompt from registering as an approval gate.
	if promptArea == "" {
		if approvalPattern.MatchString(chrome) {
			return Observation{State: StateApproval}, true
		}
		if modalPattern.MatchString(chromeTail) {
			return Observation{State: StateModal}, true
		}
	}

	if isProcessingState(captureOutput) {
		return Observation{
			State:     StateProcessing,
			Prompt:    userText,
			promptBox: promptArea,
			pasteChip: pasteChip,
		}, true
	}
	if userText != "" {
		return Observation{
			State:     StateTyping,
			Prompt:    userText,
			promptBox: promptArea,
			pasteChip: pasteChip,
		}, true
	}
	if hasPromptIndicator(promptArea) {
		return Observation{
			State:     StateIdle,
			promptBox: promptArea,
		}, true
	}
	return Observation{State: StateUnknown}, true
}

// InputMode selects unbracketed paste for messages over pasteThreshold and literal
// keystrokes otherwise. Claude Code detects bursts of literal newlines as paste on its
// own, whereas bracketed multiline pastes collapse in ways that break submission.
func (c *ClaudeCode) InputMode(text string) InputMode {
	if len(text) > pasteThreshold {
		return InputPaste
	}
	return InputKeys
}

// ClearInputKeys returns C-u to clear Claude Code's prompt line.
// Escape is avoided because one press does not clear text and a press on an empty
// prompt opens the rewind modal.
func (c *ClaudeCode) ClearInputKeys() []string {
	return []string{tmux.KeyClearLine}
}

func (c *ClaudeCode) SubmitKeys() []string {
	return []string{tmux.KeyEnter}
}

func findStatsLine(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if usageStatsPattern.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func isSeparator(line string) bool {
	return separatorPattern.MatchString(strings.TrimSpace(line))
}

// extractPromptArea finds the prompt text by anchoring on the stats line and locating
// the two horizontal separators above it.
func extractPromptArea(output string) string {
	lines := strings.Split(output, "\n")
	statsIdx := findStatsLine(lines)
	if statsIdx < 0 {
		return ""
	}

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

func isProcessingState(captureOutput string) bool {
	return activityPattern.MatchString(captureOutput) ||
		interruptPattern.MatchString(captureOutput)
}

func hasPromptIndicator(promptArea string) bool {
	return promptPattern.MatchString(strings.TrimSpace(promptArea))
}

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

func isHintText(text string) bool {
	return hintPattern.MatchString(strings.TrimSpace(text))
}
