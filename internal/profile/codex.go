package profile

import (
	"regexp"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

type Codex struct{}

var (
	codexModel       = regexp.MustCompile(`(?i)^  gpt-[0-9][^·]* · `)
	codexPaste       = regexp.MustCompile(`^\[Pasted Content [0-9]+ chars?\]$`)
	codexBusy        = regexp.MustCompile(`(?m)^[•◦] .*\(.*esc to interrupt\)`)
	codexFooterModal = regexp.MustCompile(`(?i)^  (?:\d+\.\s|enter\s+(?:to\s+)?(?:confirm|select)|esc\s+(?:to\s+)?(?:cancel|back))`)
)

const maxCodexFooterLines = 4

func (c *Codex) Name() string { return "codex" }

func (c *Codex) Observe(capture string) (Observation, bool) {
	lines := splitLines(capture)
	if len(lines) == 0 {
		return Observation{}, false
	}
	footer := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(footer, "enter select · esc back") && strings.Contains(capture, "Select Model and Effort") {
		return Observation{State: StateModal}, true
	}
	// Codex draws the composer edges as rules or as blank rows with a background.
	// In narrow panes or long worktree paths, the status line wraps onto multiple
	// indented lines above the shortcuts footer.
	end := len(lines) - 1
	for stepped := 0; stepped < maxCodexFooterLines && end > 0 && !codexModel.MatchString(lines[end]); stepped++ {
		if !strings.HasPrefix(lines[end], "  ") || codexFooterModal.MatchString(lines[end]) {
			break
		}
		end--
	}
	if end < 3 || !codexModel.MatchString(lines[end]) {
		return Observation{}, false
	}
	end--
	edge := lines[end]
	if edge != "" && !horizontalRulePattern.MatchString(edge) {
		return Observation{}, false
	}
	for start := end - 1; start > 0; start-- {
		line := lines[start]
		if line == "" || strings.HasPrefix(line, "  ") {
			continue
		}
		if !(line == "›" || strings.HasPrefix(line, "› ")) || lines[start-1] != edge {
			break
		}
		box := strings.Join(lines[start:end], "\n")
		text := strings.TrimSpace(strings.TrimPrefix(box, "›"))
		if text == "Ask Codex to do anything" && strings.Contains(footer, "? for shortcuts") {
			text = ""
		}
		obs := Observation{State: StateIdle, Prompt: text, promptBox: box, pasteChip: codexPaste.MatchString(text)}
		above := strings.Join(tailNonEmpty(lines[:start-1], 4), "\n")
		switch {
		case codexBusy.MatchString(above):
			obs.State = StateProcessing
		case text != "":
			obs.State = StateTyping
		}
		return obs, true
	}
	return Observation{}, false
}

func (c *Codex) InputMode(string) InputMode { return InputBracketedPaste }
func (c *Codex) ClearInputKeys() []string   { return []string{tmux.KeyClearLine} }
func (c *Codex) SubmitKeys() []string       { return []string{tmux.KeyEnter} }
