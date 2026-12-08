package profile

import (
	"regexp"
	"strings"
)

// horizontalRulePattern matches a full-width rule starting at column 0 (including
// labeled rules such as Claude Code's "──── session ──"). Anchoring at column 0
// prevents indented preview box borders from matching.
var horizontalRulePattern = regexp.MustCompile(`^─{10,}`)

// splitLines normalizes line endings, splits capture into lines, and drops trailing
// empty rows that tmux pads to fill the pane height.
func splitLines(capture string) []string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(capture, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// lastRuleIndex returns the index of the lowest full-width horizontal rule, or -1.
func lastRuleIndex(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if horizontalRulePattern.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

// tailNonEmpty returns up to limit non-empty lines from the end of lines, in original
// top-to-bottom order.
func tailNonEmpty(lines []string, limit int) []string {
	if limit <= 0 {
		return nil
	}
	var rev []string
	for i := len(lines) - 1; i >= 0 && len(rev) < limit; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			rev = append(rev, lines[i])
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// bottomChrome returns the terminal chrome region below the lowest full-width rule.
// When no full-width rule exists (such as a compact approval dialog), it falls back to
// the last fallback non-empty lines. It never crosses back above a full-width rule, so
// scrollback and mid-turn tips cannot leak into chrome detection.
func bottomChrome(lines []string, fallback int) []string {
	if idx := lastRuleIndex(lines); idx >= 0 {
		return lines[idx+1:]
	}
	return tailNonEmpty(lines, fallback)
}

// normalizeWhitespace collapses all whitespace runs into single spaces so wrapped
// terminal text compares cleanly against the original message.
func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
