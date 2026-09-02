package modal

import "strings"

// Where a dialog sits in a captured frame.
//
// Everything here is geometry — which line is the footer, which lines are the body — and
// none of it knows what kind of dialog it has found. That separation is what lets the
// classification rules stay short: they ask this file where to look and then read only
// there, instead of scanning the whole capture and matching whatever the conversation
// happens to contain.

// footerSearchDepth bounds how far above the last line a dialog footer may sit.
//
// Sized for what renders below a footer: the composer, which wraps a long queued message
// over several lines, plus a "Jump to bottom" hint and the blank lines between them. Well
// short of the scrollback, which is what keeps quoted key hints out.
const footerSearchDepth = 12

// dialogFooterIndex returns the line holding the dialog's key hints, or -1.
//
// Searched upward from the bottom for the lowest key-hint line, rather than taken as the
// last non-empty line. Below an open dialog Claude Code may render the prompt composer
// holding queued text, and a scrolled pane adds a "Jump to bottom" hint under that. Both
// are lower than the footer and neither is a key-hint line.
//
// The search is bounded to the frame's lower region so a key hint quoted in the
// conversation cannot be mistaken for a live dialog's own. Callers still have to find the
// dialog's rules above whatever this returns, which is the check that actually carries the
// weight.
func dialogFooterIndex(lines []string) int {
	last := lastNonEmptyIndex(lines)
	if last < 0 {
		return -1
	}
	floor := last - footerSearchDepth
	if floor < 0 {
		floor = 0
	}
	for i := last; i >= floor; i-- {
		if anyDialogFooter.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

// dialogRegion returns the half-open line range holding the dialog's body.
//
// Anchored on the two rules Claude Code draws around a dialog, found by walking up from
// the footer. Walking up from the footer rather than down from the top is what keeps
// scrollback out: however many rules the conversation above contains, the two nearest the
// footer are the dialog's own.
func dialogRegion(lines []string, footer int) (int, int, bool) {
	if footer < 0 {
		return 0, 0, false
	}

	bottom := -1
	for i := footer - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			bottom = i
			break
		}
	}
	if bottom < 1 {
		return 0, 0, false
	}
	top := -1
	for i := bottom - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			top = i
			break
		}
	}
	if top < 0 || bottom-top <= 1 {
		return 0, 0, false
	}
	return top + 1, bottom, true
}

// isRule reports whether a line is one of the dialog's horizontal rules.
//
// Strict — every rune must be a horizontal box-drawing character — where the sibling
// check in package profile matches any line merely containing a run of them. That
// looseness is load-bearing there and wrong here: a preview panel's own border
// ("┌────────┐") and the option line that shares its row both contain long dash runs, and
// treating either as a rule would cut the dialog body in half.
func isRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r != '─' && r != '━' {
			return false
		}
	}
	return true
}

func lastNonEmptyIndex(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return i
		}
	}
	return -1
}

// normalize collapses internal whitespace so a label wrapped or padded by the renderer
// still compares equal to what a caller typed.
func normalize(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
