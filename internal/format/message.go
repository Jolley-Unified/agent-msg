package format

import (
	"fmt"
	"strings"
)

// FormatMessage formats a message with a header indicating source and target.
// If respond is true, instructions for replying are appended after the body.
func FormatMessage(source, target, body string, respond bool) string {
	header := formatHeader(source, target)
	msg := header + " " + body
	if respond {
		msg += respondBlock(source)
	}
	return msg
}

// formatHeader returns the "[source -> target]" prefix.
func formatHeader(source, target string) string {
	return fmt.Sprintf("[%s -> %s]", source, target)
}

// respondBlock returns the respond instructions block for a given source.
// Sources containing whitespace (such as Claude Desktop names like "VR Panes") are
// quoted so the reply command parses as one -t argument.
func respondBlock(source string) string {
	targetArg := source
	if strings.ContainsAny(source, " \t") {
		targetArg = fmt.Sprintf("%q", source)
	}
	return fmt.Sprintf(
		"\n\n(%s has requested a response. Respond with: `agent-msg -t %s <your response>`)",
		source, targetArg,
	)
}

// Truncate shortens a string for display, replacing newlines with spaces.
func Truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
