package profile

import "strings"

// pasteThreshold is the character length above which TUIs switch from literal
// keystrokes to a tmux paste buffer to avoid tmux send-keys truncation.
const pasteThreshold = 500

// State represents the current state of a TUI pane.
type State int

const (
	StateUnknown    State = iota
	StateIdle             // ready for input, prompt visible
	StateTyping           // user has text in prompt
	StateProcessing       // agent is generating output
	StateApproval         // waiting for tool/plan/workspace approval
	StateModal            // a dialog owns the keyboard (rewind, picker, settings)
)

func (s State) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateTyping:
		return "typing"
	case StateProcessing:
		return "processing"
	case StateApproval:
		return "approval"
	case StateModal:
		return "modal"
	default:
		return "unknown"
	}
}

// AcceptsInput reports whether a state can receive an injected message without --force.
//
// StateTyping qualifies because the caller waits for a typing lull and restores the
// user's text afterward; every other non-idle state means something else owns input.
func (s State) AcceptsInput() bool {
	return s == StateIdle || s == StateTyping
}

// InputMode specifies how text must enter a TUI's prompt buffer.
type InputMode int

const (
	// InputKeys sends literal keystrokes via `tmux send-keys -l`.
	InputKeys InputMode = iota
	// InputPaste delivers text via an unbracketed tmux paste buffer.
	InputPaste
	// InputBracketedPaste delivers text wrapped in terminal paste escapes (-p),
	// so the TUI keeps newlines as text instead of submitting each line.
	InputBracketedPaste
)

// Observation is the parsed reading of one captured terminal frame.
//
// Computing one value per capture guarantees that TUI detection, state classification,
// prompt reading, and buffer matching all agree on the same frame dissection.
type Observation struct {
	State  State
	Prompt string

	// promptBox keeps the raw un-trimmed lines inside the prompt box. Comparing it
	// detects when a clear key deletes a blank line without changing trimmed Prompt.
	promptBox string

	// pasteChip is true when the TUI collapsed a paste into a placeholder chip
	// (such as Claude Code's "[Pasted text #1]" or agy's "[Pasted text #1 +18 lines]").
	pasteChip bool

	// scrolledTail holds the visible trailing lines when the TUI scrolled the top
	// of a tall prompt out of view (such as agy's "↑ 10 more lines").
	scrolledTail string
}

// HasPasteChip reports whether the observed prompt contains a collapsed paste placeholder
// whose original text cannot be read back from the screen.
func (o Observation) HasPasteChip() bool {
	return o.pasteChip
}

// Contains reports whether the observed prompt holds expected text — verbatim or
// wrapped, collapsed to a TUI paste chip, or scrolled to its visible trailing lines.
func (o Observation) Contains(expected string) bool {
	normExpected := normalizeWhitespace(expected)
	if normExpected == "" {
		return false
	}
	if o.pasteChip {
		return true
	}
	if o.scrolledTail != "" {
		normTail := normalizeWhitespace(o.scrolledTail)
		return normTail != "" && strings.HasSuffix(normExpected, normTail)
	}
	return strings.Contains(normalizeWhitespace(o.Prompt), normExpected)
}

// SamePromptBuffer reports whether two observations show the same prompt text and
// raw prompt box layout.
func (o Observation) SamePromptBuffer(other Observation) bool {
	return o.Prompt == other.Prompt && o.promptBox == other.promptBox
}

// TUIProfile defines how to observe and drive one TUI application in a tmux pane.
type TUIProfile interface {
	// Name returns the profile identifier (for example "claude-code", "agy", "codex").
	Name() string

	// Observe parses one captured frame. ok is false when the frame does not
	// belong to this TUI.
	Observe(captureOutput string) (obs Observation, ok bool)

	// InputMode selects how text must be injected into this TUI's prompt.
	InputMode(text string) InputMode

	// ClearInputKeys returns one clear step's key sequence for the prompt.
	ClearInputKeys() []string

	// SubmitKeys returns the key sequence that submits the prompt.
	SubmitKeys() []string
}
