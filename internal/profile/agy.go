package profile

import (
	"regexp"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// Agy implements TUIProfile for the Google Antigravity CLI (`agy`).
//
// Patterns anchor strictly on chrome agy draws itself (prompt rules, dialog footers,
// column-0 spinners, mode placeholders), never on the statusline — that line is a
// user-configured script and may be absent or customized on any machine.
type Agy struct{}

var (
	// agyBannerPattern matches the startup splash shown before conversation scrolls past.
	agyBannerPattern = regexp.MustCompile(`Antigravity CLI`)

	// agyRulePattern matches full-width prompt box rules starting at column 0.
	// Anchoring at column 0 stops an indented dashed line inside a pasted message
	// from closing the prompt box early.
	agyRulePattern = regexp.MustCompile(`^─{20,}$`)

	// agyBackgroundJobPattern matches one row of the tray that agy draws between the
	// prompt box and the statusline while a background command or timer runs
	// (for example "  ● [19:41:26] make test running" or "  ● [16:13:40] 1m 15s timer running").
	agyBackgroundJobPattern = regexp.MustCompile(`^\s*\S\s+\[\d{2}:\d{2}:\d{2}\]\s`)

	// agyPromptPattern matches agy's plain ASCII '>' prompt marker.
	agyPromptPattern = regexp.MustCompile(`^>(\s|$)`)

	// agyPlaceholderPattern matches the mode hint rendered inside an empty prompt box
	// (e.g. "Auto mode: edits & safe commands auto-approved (shift+tab to cycle)").
	agyPlaceholderPattern = regexp.MustCompile(`(?i)^[a-z][a-z0-9 -]*mode:.*\(shift\+tab to cycle\)$`)

	// agyScrollIndicatorPattern matches the top row agy renders when a tall prompt
	// scrolls out of view (e.g. "↑ 10 more lines").
	agyScrollIndicatorPattern = regexp.MustCompile(`^↑\s+\d+\s+more\s+lines?$`)

	// agyPasteChipPattern matches the placeholder chip that agy renders in place of a
	// long or multi-line paste (for example "[Pasted text #1 +18 lines]" or "[Pasted text #2 1200 chars]").
	agyPasteChipPattern = regexp.MustCompile(`\[Pasted text #\d+[^\]]*\]`)

	// agyDialogFooterPattern matches the key-hint footer rendered at the bottom of
	// agy overlays (trust, command/edit permission, question picker, /model, /config,
	// /usage). Uses agy's bare imperative phrasing, disjoint from Claude Code's "to navigate".
	agyDialogFooterPattern = regexp.MustCompile(`(?i)↑/↓\s*(?:Navigate|Scroll)|enter\s+(?:Select|Confirm)|esc\s+(?:Skip|Go Back|Clear Search|Close)`)

	// agyAutocompleteFooterPattern identifies the slash-command completion dropdown
	// drawn below the prompt box while typing a slash command.
	agyAutocompleteFooterPattern = regexp.MustCompile(`(?i)tab\s+Complete`)

	// agyApprovalFooterPattern matches permission-prompt key hints on the footer.
	agyApprovalFooterPattern = regexp.MustCompile(`(?i)\btab\s+Amend\b`)

	// agyApprovalBodyPattern matches workspace trust and tool permission prompt wording.
	agyApprovalBodyPattern = regexp.MustCompile(`(?i)Do you trust the contents of this project|I trust this folder|Requesting permission for:|Run this command\?`)

	// agySpinnerPattern matches agy's column-0 braille working spinner.
	agySpinnerPattern = regexp.MustCompile(`^[\x{2800}-\x{28FF}]\s`)

	// agyTipPattern matches the processing-only column-0 tip gutter directly above the
	// prompt box, catching frames captured while the spinner glyph is repainted.
	agyTipPattern = regexp.MustCompile(`^└\s*Tip:`)

	// agyStepItemPattern matches lines of agy's live checklist rendered between the
	// braille spinner and the prompt box top rule (for example "  ⎿  ✓ Step" or
	// "     ● Running tests").
	agyStepItemPattern = regexp.MustCompile(`^\s*(?:⎿\s+)?[✓✗●○⊘]\s`)
)

const (
	agyMaxPromptRows      = 40
	agyFooterTailLines    = 3
	agyMaxTipWrapLines    = 2
	agyDialogBodyLines    = 16
	agyAutocompleteMaxGap = 20
	agyStatuslineMaxRows  = 2
)

type agyPromptBox struct {
	topRule      int
	bottomRule   int
	prompt       string
	raw          string
	scrolledTail string
}

func (a *Agy) Name() string {
	return "agy"
}

// Observe parses one captured frame for Antigravity CLI.
//
// Region order is load-bearing and strictly anchored so scrollback prose cannot poison
// live state:
//  1. Bottom key-hint footer (dialogs win over any prompt box rendered above them,
//     such as /model or /config, except for slash-command autocomplete dropdowns).
//  2. Live prompt box at the bottom of the frame, with processing checked in the status
//     zone directly above its top rule (agy keeps an empty prompt box on screen mid-turn).
//  3. Approval wording at the bottom without a footer, or the booting startup splash.
func (a *Agy) Observe(captureOutput string) (Observation, bool) {
	lines := splitLines(captureOutput)
	if len(lines) == 0 {
		return Observation{}, false
	}

	if footerIdx, footer, ok := findAgyFooter(lines); ok {
		if agyAutocompleteFooterPattern.MatchString(footer) {
			if box, found := findAgyPromptBoxAbove(lines, footerIdx, agyAutocompleteMaxGap); found &&
				strings.HasPrefix(box.prompt, "/") {
				return observeAgyPromptBox(lines, box), true
			}
		}
		if isAgyApprovalDialog(lines, footerIdx, footer) {
			return Observation{State: StateApproval}, true
		}
		return Observation{State: StateModal}, true
	}

	if box, ok := findAgyPromptBoxAtBottom(lines); ok {
		return observeAgyPromptBox(lines, box), true
	}

	tailBody := strings.Join(tailNonEmpty(lines, agyDialogBodyLines), "\n")
	if agyApprovalBodyPattern.MatchString(tailBody) {
		return Observation{State: StateApproval}, true
	}
	if agyBannerPattern.MatchString(captureOutput) {
		return Observation{State: StateUnknown}, true
	}
	return Observation{}, false
}

// InputMode selects bracketed paste for multi-line or long text and literal keystrokes
// for short single-line text.
//
// agy submits on every raw newline, so multi-line messages — regardless of length —
// must arrive bracketed or each line fires as a separate turn.
func (a *Agy) InputMode(text string) InputMode {
	if strings.Contains(text, "\n") || len(text) > pasteThreshold {
		return InputBracketedPaste
	}
	return InputKeys
}

// ClearInputKeys sends two C-u presses per step.
//
// In agy, one C-u clears the current line's text and leaves an empty row; the second
// C-u removes that empty row so multi-line drafts shrink cleanly every step. On an
// empty prompt, C-u is a safe no-op (unlike Escape, which skips open dialogs).
func (a *Agy) ClearInputKeys() []string {
	return []string{tmux.KeyClearLine, tmux.KeyClearLine}
}

func (a *Agy) SubmitKeys() []string {
	return []string{tmux.KeyEnter}
}

func observeAgyPromptBox(lines []string, box agyPromptBox) Observation {
	obs := Observation{
		Prompt:       box.prompt,
		promptBox:    box.raw,
		pasteChip:    agyPasteChipPattern.MatchString(box.prompt),
		scrolledTail: box.scrolledTail,
	}
	if isAgyProcessingAbove(lines, box.topRule) {
		obs.State = StateProcessing
		return obs
	}
	if box.prompt != "" || box.scrolledTail != "" {
		obs.State = StateTyping
		return obs
	}
	obs.State = StateIdle
	return obs
}

// isAgyProcessingAbove walks structurally up from the prompt box top rule through
// any live checklist items or wrapped tip continuation lines to the column-0 status
// line directly above them. Walking by structure instead of a fixed line budget
// handles tall update_steps checklists (up to 12 items) without leaking into scrollback.
func isAgyProcessingAbove(lines []string, topRule int) bool {
	wrapSkipped := 0
	for i := topRule - 1; i >= 0; i-- {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if wrapSkipped > 0 {
				return false
			}
			continue
		}
		if agySpinnerPattern.MatchString(line) || agyTipPattern.MatchString(line) {
			return true
		}
		if agyStepItemPattern.MatchString(line) {
			wrapSkipped = 0
			continue
		}
		if strings.HasPrefix(line, "  ") && wrapSkipped < agyMaxTipWrapLines {
			wrapSkipped++
			continue
		}
		return false
	}
	return false
}

// findAgyFooter scans only the bottom agyFooterTailLines non-empty lines for an agy
// dialog key-hint footer. Because a prompt box is at least 3 non-empty lines tall,
// this window can never reach scrollback or tip lines above a live prompt box.
func findAgyFooter(lines []string) (int, string, bool) {
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < agyFooterTailLines; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		seen++
		if agyDialogFooterPattern.MatchString(trimmed) {
			return i, trimmed, true
		}
	}
	return -1, "", false
}

// isAgyApprovalDialog inspects the footer and the dialog body immediately above it
// (never crossing above a prompt box rendered above an overlay like /model).
func isAgyApprovalDialog(lines []string, footerIdx int, footer string) bool {
	if agyApprovalFooterPattern.MatchString(footer) {
		return true
	}
	start := footerIdx - agyDialogBodyLines
	if start < 0 {
		start = 0
	}
	if box, found := findAgyPromptBoxAbove(lines, footerIdx, agyDialogBodyLines+agyMaxPromptRows); found && box.bottomRule+1 > start {
		start = box.bottomRule + 1
	}
	body := strings.Join(lines[start:footerIdx], "\n")
	return agyApprovalBodyPattern.MatchString(body)
}

func isAgyRule(line string) bool {
	return agyRulePattern.MatchString(strings.TrimRight(line, " \t\r"))
}

// findAgyPromptBoxAtBottom locates the live prompt box near the bottom of the frame,
// allowing at most agyStatuslineMaxRows non-empty statusline rows below its closing rule.
func findAgyPromptBoxAtBottom(lines []string) (agyPromptBox, bool) {
	box, ok := findAgyPromptBoxAbove(lines, len(lines), len(lines))
	if !ok {
		return agyPromptBox{}, false
	}
	below := lines[endOfAgyBackgroundJobs(lines, box.bottomRule+1):]
	if countNonEmpty(below) > agyStatuslineMaxRows {
		return agyPromptBox{}, false
	}
	return box, true
}

// endOfAgyBackgroundJobs returns the index after any closed tray strips of background job
// or timer rows starting at start. It returns start when no closed tray sits at start.
func endOfAgyBackgroundJobs(lines []string, start int) int {
	pos := start
	for pos < len(lines) {
		end := pos
		for end < len(lines) && agyBackgroundJobPattern.MatchString(lines[end]) {
			end++
		}
		if end == pos || end == len(lines) || !isAgyRule(lines[end]) {
			break
		}
		pos = end + 1
	}
	return pos
}

// findAgyPromptBoxAbove locates the lowest fenced '>' prompt box whose closing rule
// lies before beforeIdx and within maxGap lines of beforeIdx.
func findAgyPromptBoxAbove(lines []string, beforeIdx, maxGap int) (agyPromptBox, bool) {
	minBottom := beforeIdx - maxGap
	if minBottom < 2 {
		minBottom = 2
	}
	for bottom := beforeIdx - 1; bottom >= minBottom; bottom-- {
		if !isAgyRule(lines[bottom]) {
			continue
		}
		topLimit := bottom - agyMaxPromptRows - 1
		if topLimit < 0 {
			topLimit = 0
		}
		for top := bottom - 2; top >= topLimit; top-- {
			if !isAgyRule(lines[top]) {
				continue
			}
			firstRow := strings.TrimRight(lines[top+1], " \t\r")
			if !agyPromptPattern.MatchString(firstRow) {
				break
			}
			return parseAgyPromptBox(lines, top, bottom), true
		}
	}
	return agyPromptBox{}, false
}

func parseAgyPromptBox(lines []string, topRule, bottomRule int) agyPromptBox {
	rows := lines[topRule+1 : bottomRule]
	raw := strings.Join(rows, "\n")

	firstRow := strings.TrimRight(rows[0], " \t\r")
	firstText := strings.TrimSpace(strings.TrimPrefix(firstRow, ">"))

	if agyScrollIndicatorPattern.MatchString(firstText) {
		var visible []string
		for _, row := range rows[1:] {
			visible = append(visible, strings.TrimSpace(row))
		}
		tail := strings.TrimSpace(strings.Join(visible, "\n"))
		return agyPromptBox{
			topRule:      topRule,
			bottomRule:   bottomRule,
			prompt:       tail,
			raw:          raw,
			scrolledTail: tail,
		}
	}

	if len(rows) == 1 && agyPlaceholderPattern.MatchString(firstText) {
		return agyPromptBox{
			topRule:    topRule,
			bottomRule: bottomRule,
			raw:        raw,
		}
	}

	body := make([]string, 0, len(rows))
	body = append(body, firstText)
	for _, row := range rows[1:] {
		body = append(body, strings.TrimSpace(row))
	}
	return agyPromptBox{
		topRule:    topRule,
		bottomRule: bottomRule,
		prompt:     strings.TrimSpace(strings.Join(body, "\n")),
		raw:        raw,
	}
}

func countNonEmpty(lines []string) int {
	n := 0
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}
