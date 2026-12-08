package profile

import (
	"testing"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

var cc = &ClaudeCode{}

// The fixtures below are verbatim `tmux capture-pane -p` output from Claude Code 2.1.220,
// captured 2026-07-27 against live panes. Keeping them literal is the point: every state
// bug this package has had came from guessing at the rendering instead of recording it.

const idlePane = `⏺ Now both the source and cache are fixed.

✻ Baked for 41s

───────────────────────────────────── mc-agent-msg-optimizer/01-spiral-103320 ──
❯
────────────────────────────────────────────────────────────────────────────────
  5h:9%(3h10m)▼27 wk:31%(2d20h)▼18 fable:18%(2d20h)▼31 | ctx:14%
  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents`

// A resting pane whose statusline carries no reset parenthetical. statusline.sh drops it
// whenever the reset time is unknown or unparseable, emitting the percentage and the pace
// marker alone. The conversation above deliberately contains approval-shaped prose: with
// the anchor unfindable there is no prompt area, and the dialog patterns then scan the
// whole capture and read that prose as a live approval gate.
const idlePaneWithoutResetParenthetical = `⏺ I can allow either one — do you want to proceed with the second?

✻ Baked for 41s

───────────────────────────────────── mc-agent-msg-optimizer/01-spiral-103320 ──
❯
────────────────────────────────────────────────────────────────────────────────
  5h:9%▼27 wk:31%(2d20h)▼18 fable:18%(2d20h)▼31 | ctx:14%
  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents`

const typingPane = `  One more question about the approach.

────────────────────────────────────────────────────────────────────────────────
❯ I was typing something here
────────────────────────────────────────────────────────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)`

const multilineTypingPane = `  Some agent output above.

────────────────────────────────────────────────────────────────────────────────
❯ > Previous quoted text from the agent

  Currently I'm typing a long response that wraps
  to multiple lines in the prompt area
────────────────────────────────────────────────────────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)`

// processingPane is a turn in flight. The working indicator renders *above* the prompt
// separator — not on the status line — and carries an elapsed-time parenthetical.
const processingPane = `✽ Gesticulating… (31s · ↓ 813 tokens)

──────────────────────────────── mc-unopenable-claims-issue/01-spiral-102208 ──
❯
────────────────────────────────────────────────────────────────────────────────
  5h:9%(3h9m)▼27 wk:31%(2d19h)▼18 fable:18%(2d19h)▼31 | ctx:53%
  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents`

// compactingPane is the same shape with a different verb — proof the pattern keys on the
// elapsed-time parenthetical rather than on a list of known spinner words.
const compactingPane = `❯ /compact
· Compacting conversation… (45s)
  ▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱ 39%
────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────
  5h:13%(2h48m)▼30 wk:32%(2d19h)▼18 fable:18%(2d19h)▼32 | ctx:6%
  ⏸ manual mode on · ← for agents`

// busyButIdleLookingPane is a session the registry reported as "busy" while rendering
// nothing that distinguishes it from a resting prompt. It is the reason this package
// cannot be the only signal — see TestBusyIsSometimesUnscrapeable.
const busyButIdleLookingPane = `  ⎿  Tip: Share Claude Code and earn $10 in usage credits · /passes

──────────────────────── mc-stop-keeper-mission-control/01-spiral-102217 ──
❯
────────────────────────────────────────────────────────────────────────────────
  5h:9%(3h9m)▼27 wk:31%(2d19h)▼18 fable:18%(2d19h)▼31 | ctx:22%
  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents`

// approvalProsePane is a resting pane whose conversation happens to be approval-shaped:
// "Yes — … no …" on one line matches the approval pattern's yes/no alternate. Derived from
// a live 2026-08-04 capture of a pane the messenger had refused for six days as "approval
// prompt open" — the match came and went with line-wrap luck. The prompt box still being
// on screen is what proves no dialog is up: a real dialog replaces it.
const approvalProsePane = `⏺ Yes — the plist runs the Go daemon (~/.local/bin/mission-controld), and the response has no Server header.

───────────────────────────────────── mc-https-github-com-unifiedhealth/01-spiral-103353 ──
❯
────────────────────────────────────────────────────────────────────────────────
  5h:11%(0h50m)▼72 wk:40%(1d23h)▼22 fable:52%(1d23h)▼10 | ctx:47%
  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents`

// approvalPane is a real tool-permission prompt. Injecting here would pick a menu entry.
const approvalPane = ` Read file
  Read(/tmp/am-handoff.md)
 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, allow reading from tmp/ during this session
   3. No
 Esc to cancel · Tab to amend`

// questionPickerPane is an AskUserQuestion picker. It replaces the prompt area *and* the
// status line, which is why detection used to fail here and report "not Claude Code".
const questionPickerPane = `
────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · Tab to switch questions ·
Esc to cancel`

// rewindPane is the menu that Escape opens on an already-empty prompt. The session
// registry reports this one as "idle", so the scrape is the only thing that sees it.
const rewindPane = `────────────────────────────────────────────────────────────────────────────────
  Rewind
  Restore the code and/or conversation to the point before…
   ↑ 1 more above
    /compact
    No code changes
    [mc-agent-msg-optimizer:0.0 -> am-probe:0.0] Name three tmux subcommands.
    No code changes
  ❯ (current)
  Enter to continue · Esc to cancel`

const nonCCPane = `joshuajolley@Joshuas-MacBook-Pro ~ % ls
Desktop  Documents  Downloads
joshuajolley@Joshuas-MacBook-Pro ~ %`

func TestObserveDetectTUI(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect bool
	}{
		{"idle CC pane", idlePane, true},
		{"typing CC pane", typingPane, true},
		{"processing CC pane", processingPane, true},
		{"approval CC pane", approvalPane, true},
		{"question picker", questionPickerPane, true},
		{"rewind menu", rewindPane, true},
		{"plain shell", nonCCPane, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := cc.Observe(tt.input)
			if got != tt.expect {
				t.Errorf("Observe ok = %v, want %v", got, tt.expect)
			}
		})
	}
}

func TestObserveState(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect State
	}{
		{"idle", idlePane, StateIdle},
		{"typing", typingPane, StateTyping},
		{"multiline typing", multilineTypingPane, StateTyping},
		{"processing", processingPane, StateProcessing},
		{"compacting", compactingPane, StateProcessing},
		{"approval", approvalPane, StateApproval},
		{"approval-shaped prose, prompt on screen", approvalProsePane, StateIdle},
		{"question picker", questionPickerPane, StateModal},
		{"rewind menu", rewindPane, StateModal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obs, ok := cc.Observe(tt.input)
			if !ok {
				t.Fatalf("Observe ok = false, want true")
			}
			if obs.State != tt.expect {
				t.Errorf("Observe.State = %v, want %v", obs.State, tt.expect)
			}
		})
	}
}

// TestStatesRefusingInput pins the safety contract: only idle and typing may be written
// to. A regression that lets a modal or an in-flight turn through would answer a dialog
// on the user's behalf or interleave with a running turn.
func TestStatesRefusingInput(t *testing.T) {
	refuse := []struct {
		name  string
		input string
	}{
		{"processing", processingPane},
		{"compacting", compactingPane},
		{"approval", approvalPane},
		{"question picker", questionPickerPane},
		{"rewind menu", rewindPane},
	}
	for _, tt := range refuse {
		t.Run(tt.name, func(t *testing.T) {
			obs, _ := cc.Observe(tt.input)
			if obs.State.AcceptsInput() {
				t.Errorf("Observe.State = %v, which accepts input; want a refusing state", obs.State)
			}
		})
	}
}

// TestBusyIsSometimesUnscrapeable documents a genuine limit rather than a bug. This
// capture came from a session the registry reported as "busy"; nothing in the rendering
// says so. It is why messenger consults the session registry first.
func TestBusyIsSometimesUnscrapeable(t *testing.T) {
	obs, _ := cc.Observe(busyButIdleLookingPane)
	if obs.State != StateIdle {
		t.Errorf("Observe.State = %v, want %v — if this now detects busy, the scrape "+
			"has gained a signal it did not have and the comment above is stale", obs.State, StateIdle)
	}
}

// TestClearInputAvoidsEscape guards both halves of the Escape trap, each of which was
// observed against a live pane: one Escape leaves the buffer intact, so the message is
// appended to the user's text and submitted with it; two Escapes clear it but the second
// lands on an empty prompt, where Escape opens the rewind menu.
func TestClearInputAvoidsEscape(t *testing.T) {
	keys := cc.ClearInputKeys()
	if len(keys) != 1 {
		t.Fatalf("ClearInputKeys returned %d keys (%v); want exactly 1", len(keys), keys)
	}
	if keys[0] != tmux.KeyClearLine {
		t.Errorf("ClearInputKeys = %v, want %q — Escape does not reliably clear the "+
			"buffer and opens the rewind menu when it is already empty", keys, tmux.KeyClearLine)
	}
}

func TestParsePromptContent(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{"idle (empty)", idlePane, ""},
		{"single line", typingPane, "I was typing something here"},
		{"multiline", multilineTypingPane, "> Previous quoted text from the agent\nCurrently I'm typing a long response that wraps\nto multiple lines in the prompt area"},
		{"approval (no prompt)", approvalPane, ""},
		{"question picker (no prompt)", questionPickerPane, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obs, _ := cc.Observe(tt.input)
			if obs.Prompt != tt.expect {
				t.Errorf("Observe.Prompt = %q, want %q", obs.Prompt, tt.expect)
			}
		})
	}
}

func TestExtractPromptArea(t *testing.T) {
	area := extractPromptArea(idlePane)
	if area == "" {
		t.Error("extractPromptArea returned empty for idle pane")
	}
}

func TestRegistryDetect(t *testing.T) {
	reg := NewRegistry()
	p, obs := reg.Detect(idlePane)
	if p == nil {
		t.Fatal("expected to detect a profile")
	}
	if p.Name() != "claude-code" {
		t.Errorf("detected %q, want %q", p.Name(), "claude-code")
	}
	if obs.State != StateIdle {
		t.Errorf("detected state %v, want %v", obs.State, StateIdle)
	}

	p, _ = reg.Detect(nonCCPane)
	if p != nil {
		t.Errorf("expected nil for non-CC pane, got %q", p.Name())
	}
}

// The statusline anchor has to survive its own optional parts. When it does not, the pane
// has no prompt area, every dialog pattern is turned loose on the whole capture, and
// ordinary conversation reads as an approval gate — the failure this repo has now shipped
// twice from two different causes.
func TestIdleSurvivesAStatuslineWithNoResetParenthetical(t *testing.T) {
	if got := extractPromptArea(idlePaneWithoutResetParenthetical); got == "" {
		t.Fatal("no prompt area found; the stats-line anchor did not match without its parenthetical")
	}
	obs, ok := cc.Observe(idlePaneWithoutResetParenthetical)
	if !ok || obs.State != StateIdle {
		t.Errorf("Observe = (%v, %v), want (%v, true); the prose above the prompt is conversation, not a gate", obs.State, ok, StateIdle)
	}
}
