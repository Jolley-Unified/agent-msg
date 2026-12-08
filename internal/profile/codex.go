package profile

import "github.com/joshuajolley/agent-msg/internal/tmux"

// Codex is a stub TUI profile for OpenAI Codex CLI.
type Codex struct{}

func (c *Codex) Name() string {
	return "codex"
}

func (c *Codex) Observe(captureOutput string) (Observation, bool) {
	return Observation{}, false
}

func (c *Codex) InputMode(text string) InputMode {
	if len(text) > pasteThreshold {
		return InputPaste
	}
	return InputKeys
}

func (c *Codex) ClearInputKeys() []string {
	return []string{tmux.KeyEscape}
}

func (c *Codex) SubmitKeys() []string {
	return []string{tmux.KeyEnter}
}
