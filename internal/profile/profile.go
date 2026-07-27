package profile

// State represents the current state of a TUI pane.
type State int

const (
	StateUnknown    State = iota
	StateIdle             // ready for input, prompt visible
	StateTyping           // user has text in prompt
	StateProcessing       // agent is generating output
	StateApproval         // waiting for tool/plan approval
	StateModal            // a dialog owns the keyboard (rewind, picker, question)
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

// AcceptsInput reports whether a state can receive an injected message.
//
// StateTyping qualifies only because the caller waits for a typing lull and restores the
// user's text afterward; every other non-idle state means something else owns the keyboard.
func (s State) AcceptsInput() bool {
	return s == StateIdle || s == StateTyping
}

// TUIProfile defines how to interact with a specific TUI application.
type TUIProfile interface {
	// Name returns the profile name (e.g., "claude-code", "codex").
	Name() string

	// DetectTUI returns true if the capture-pane output matches this TUI.
	DetectTUI(captureOutput string) bool

	// DetectState determines the current state from capture-pane output.
	DetectState(captureOutput string) State

	// ParsePromptContent extracts the user's text from the prompt area.
	// Returns empty string if no user text is present.
	ParsePromptContent(captureOutput string) string

	// ClearInputKeys returns the key sequence to clear the input field.
	ClearInputKeys() []string

	// SubmitKeys returns the key sequence to submit the input.
	SubmitKeys() []string
}
