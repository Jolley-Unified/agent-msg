package profile

import "github.com/joshuajolley/agent-msg/internal/tmux"

// Codex is a stub TUI profile for OpenAI Codex CLI.
// Detection is implemented; state parsing is not yet supported.
type Codex struct{}

func (c *Codex) Name() string {
	return "codex"
}

// DetectTUI looks for Codex-specific patterns in capture output.
func (c *Codex) DetectTUI(captureOutput string) bool {
	// Codex CLI detection stub — needs real patterns once we observe the TUI
	return false
}

func (c *Codex) DetectState(captureOutput string) State {
	return StateUnknown
}

func (c *Codex) ParsePromptContent(captureOutput string) string {
	return ""
}

func (c *Codex) ClearInputKeys() []string {
	return []string{tmux.KeyEscape}
}

func (c *Codex) SubmitKeys() []string {
	return []string{tmux.KeyEnter}
}
