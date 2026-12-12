package profile

import (
	"strings"
	"testing"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

var agy = &Agy{}

// Fixtures below are verbatim `tmux capture-pane -p` captures from live Antigravity CLI
// 1.2.0 (2026-09-10) and 1.5.25 (2026-12-07) panes.

const agyIdlePane = `
? Do you prefer tabs or spaces for code indentation?
(skipped)

  You skipped the question.

────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────
[Gemini 3.8 Flash (High)] │ 5h: 31% (resets in 3h 13m) │ Weekly: 5% (resets in 6d 21h 12m) │ Context: 3.8%`

// Live Antigravity CLI 1.5.25 startup pane with dismissible banner and Auto mode placeholder.
const agyAutoModeIdlePane = `
      ▄▀▀▄        Antigravity CLI 1.5.25
     ▀▀▀▀▀▀       jolleyboy@gmail.com (Google AI Ultra)
    ▀▀▀▀▀▀▀▀      Gemini 4 Neon (XHigh)
   ▄▀▀    ▀▀▄     ~/dev/agent-msg
  ▄▀▀      ▀▀▄


 ┃ Auto is now the default agent mode
 ┃ Press Shift+Tab to switch agent modes, or change Agent Mode in /config.
 ┃ esc to dismiss
────────────────────────────────────────────────────────────────────────────────────────────────────
> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)
────────────────────────────────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 17% (resets in 1h 42m) │ Weekly: 14% (resets in 5d 3h 46m) │ Context:`

const agyPlanModeIdlePane = `────────────────────────────────────────────────────────────────────────────────────────────────────
> Plan mode: research & plan only (shift+tab to cycle)
────────────────────────────────────────────────────────────────────────────────────────────────────`

const agyAcceptEditsModeIdlePane = `────────────────────────────────────────────────────────────────────────────────────────────────────
> Accept-edits mode: file edits auto-approved (shift+tab to cycle)
────────────────────────────────────────────────────────────────────────────────────────────────────`

const agyTypingPane = `
? Do you prefer tabs or spaces for code indentation?
(skipped)

  You skipped the question.

────────────────────────────────────────────────────────────────────────
> ping me when it is done
────────────────────────────────────────────────────────────────────────
[Gemini 3.8 Flash (High)] │ 5h: 31% (resets in 3h 13m) │ Weekly: 5% (resets in 6d 21h 12m) │ Context: 3.8%`

const agyMultilinePromptPane = `────────────────────────────────────────────────────────────────────────
> [CoS P0 Alert] Target: cos:0.0
  from: com.cos.watcher (daemon)
  Entity: pipeline:107454
  Reason: human waiting
────────────────────────────────────────────────────────────────────────
[Gemini 3.8 Flash (High)] │ 5h: 39% (resets in 2h 44m) │ Weekly: 6% (resets in 6d 20h 42m) │ Context: 0.0%`

// Live Antigravity CLI 1.5.25 capture after pasting 18 lines into a 30-row pane:
// the top lines scroll behind "↑ 10 more lines".
const agyScrolledPromptPane = `────────────────────────────────────────────────────────────────────────────────────────────────────
> ↑ 10 more lines
  Line 06: The quick brown fox jumps over the lazy dog repeatedly to exceed five hundred
  characters.
  Line 07: The quick brown fox jumps over the lazy dog repeatedly to exceed five hundred
  characters.
  Line 08: extra text
  Line 09: extra text
────────────────────────────────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 17% (resets in 1h 38m) │ Weekly: 14% (resets in 5d 3h 41m) │ Context:`

// Live Antigravity CLI 1.5.25 capture while typing "/model": the autocomplete dropdown
// sits under the prompt box and carries "tab Complete". Must read as StateTyping (with
// prompt "/model"), not StateModal, or `agent-msg --raw "/compact"` fails verification.
const agySlashAutocompletePane = `────────────────────────────────────────────────────────────────────────────────────────────────────
> /model
────────────────────────────────────────────────────────────────────────────────────────────────────
> /model            Set a model, or run a single prompt on another model
  /domain-modeling  Build and sharpen a project's domain model. Use when discussing codebase ter...

  ↑/↓ Navigate · enter Select · tab Complete
[Gemini 4 Neon (XHigh)] │ 5h: 20% (resets in 1h 35m) │ Weekly: 14% (resets in 5d 3h 39m) │ Context:`

// Mid-turn 1.2.0 capture: prompt box stays on screen and empty while generating.
const agyProcessingPane = `  You skipped the question.

────────────────────────────────────────────────────────────
> Write a haiku about tmux panes.
⡿  Generating...
└ Tip: In /diff, press c to add inline comments and send them as feedback.
────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────
[Gemini 3.8 Flash (High)] │ 5h: 31% (resets in 3h 13m) │ Weekly: 5% (resets in 6d 21h 11m) │ Context: 3.8%`

// Live Antigravity CLI 1.5.25 mid-turn capture whose tip contains "tab to amend" —
// the exact phrase in Claude Code's modalPattern. Must still resolve to agy processing
// in Registry.Detect, both with and without a user statusline.
const agyProcessingWithTabToAmendTip = `○ Ran 7 commands (+5 · tmux capture-pane -t %122 -p · tmux capture-pane -t %121 -p)
○ Running (tmux capture-pane -t %107 -p) (ctrl+o to expand)
⣷  Running command... 2s
└ Tip: When rejecting an edit, press tab to amend with feedback explaining why.
──────────────────────────────────────────────────────────────────────────────────────────────────────────
>
──────────────────────────────────────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 16% (resets in 1h 44m) │ Weekly: 13% (resets in 5d 3h 48m) │ Context: 14.6%`

const agyProcessingWithTabToAmendTipNoStatusline = `○ Running (tmux capture-pane -t %107 -p) (ctrl+o to expand)
⣷  Running command... 2s
└ Tip: When rejecting an edit, press tab to amend with feedback explaining why.
──────────────────────────────────────────────────────────────────────────────────────────────────────────
>
──────────────────────────────────────────────────────────────────────────────────────────────────────────`

// Live Antigravity CLI 1.5.25 capture where an update_steps checklist sits between the
// braille spinner and the prompt box top rule (pushing the spinner 7 lines up).
const agyProcessingWithStepsChecklist = `● Running (tmux capture-pane -t %122 -p) (ctrl+o to expand)
⣟  4/6 steps · Running command... 2s
  ⎿  ✓ Create worktree off main
     ✓ Refactor tmux and profile packages
     ✓ Simplify messenger and CLI layers
     ✓ Add comprehensive unit tests
     ● Run gates and live agy verification
     ○ Merge locally and install binary
──────────────────────────────────────────────────────────────────────────────────────────────────────────
>
──────────────────────────────────────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 25% (resets in 1h 19m) │ Weekly: 15% (resets in 5d 3h 23m) │ Context: 30.5%`

// Live Antigravity CLI 1.5.25 Command permission prompt captured from pane 0.
const agyCommandPermissionPane = `Command
───────────────────────────────────────────────────────────────────────────────────────────────────────────

Reason: Overwrites the pre-existing untracked binary at /Users/joshuajolley/go/bin/sessions outside
the ~/dev/memory repository.
Requesting permission for:
   go -C ~/dev/memory install ./cmd/sessions

Run this command?
> 1. Yes, run command
  2. Yes, and always allow in this conversation for commands that start with 'go -C ~/dev/memory install
./cmd/sessions'
  3. Yes, and always allow for commands that start with 'go -C ~/dev/memory install ./cmd/sessions'
(Persist to settings.json)
  4. No, cancel

  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command
[Gemini 4 Neon (High)] │ 5h: 16% (resets in 1h 47m) │ Weekly: 13% (resets in 5d 3h 51m) │ Context: 32.5%`

const agyTrustPane = `Accessing workspace:

/private/tmp

Do you trust the contents of this project?

Antigravity CLI requires permission to read, edit, and execute files here.

> Yes, I trust this folder
  No, exit

  ↑/↓ Navigate · enter Confirm
[Gemini 3.8 Flash (High)] │ 5h: 2% (resets in 4h 59m) │ Weekly: 2% (resets in 6d 22h 57m) │ Context: 0.0%`

const agyModalPane = `────────────────────────────────────────────────────────────────────────

Question 1/1: Do you prefer tabs or spaces for indentation?

> 1. I prefer tabs.
  2. I prefer spaces.
  3. Write-in...

  ↑/↓ Navigate · enter Select · esc Skip
[Gemini 3.8 Flash (High)] │ 5h: 31% (resets in 3h 12m) │ Weekly: 5% (resets in 6d 21h 11m) │ Context: 3.8%`

// Live Antigravity CLI 1.5.25 /model overlay: renders BELOW an empty prompt box.
const agyModelOverlayPane = `────────────────────────────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────────────────────────────
Switch Model

  Search:
          ────────────────────

> Gemini 4 Neon     (current)
  Gemini 4 Carbon

Keyboard: ↑/↓ Navigate  ←/→ Effort  enter Select  esc Go Back

[Gemini 4 Neon (XHigh)] │ 5h: 20% (resets in 1h 34m) │ Weekly: 14% (resets in 5d 3h 38m) │ Context:`

// Live Antigravity CLI 1.5.25 /config overlay: renders BELOW an empty prompt box.
const agyConfigOverlayPane = `────────────────────────────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────────────────────────────
Settings

  Search:
          ────────────────────

> Agent Mode                   auto
  Animation Speed              medium

Keyboard: ↑/↓ Navigate  ←/→ Change  enter Select  esc Clear Search/Exit

[Gemini 4 Neon (XHigh)] │ 5h: 20% (resets in 1h 33m) │ Weekly: 14% (resets in 5d 3h 37m) │ Context:`

// Live Antigravity CLI 1.5.25 /usage scrollable overlay: renders BELOW an empty prompt box.
const agyUsageOverlayPane = `────────────────────────────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────────────────────────────
└ Models & Quota

  Account: test@example.com
  (1–17 of 30 lines)

  ↑/↓ Scroll · pgup/pgdown Page · ctrl+end Bottom · ctrl+home Top · esc Close
[Gemini 4 Neon (XHigh)] │ 5h: 27% (resets in 1h 16m) │ Weekly: 16% (resets in 5d 3h 20m) │ Context:`

// Constructed fixture guarding precedence: even if a picker's option row were fenced
// by rules, the dialog footer at the bottom must win over the prompt box.
const agyFencedPickerPane = `Question 1/1: Deploy to production?
────────────────────────────────────────────────────────────────────────
> 1. Yes, deploy it
────────────────────────────────────────────────────────────────────────
  ↑/↓ Navigate · enter Select · esc Skip
[Gemini 3.8 Flash (High)] │ 5h: 31% (resets in 3h 12m) │ Weekly: 5% (resets in 6d 21h 11m) │ Context: 3.8%`

const agyBannerOnlyPane = `
      ▄▀▀▄        Antigravity CLI 1.5.25
     ▀▀▀▀▀▀       jolleyboy@gmail.com (Google AI Ultra)
    ▀▀▀▀▀▀▀▀      Gemini 4 Neon (XHigh)
   ▄▀▀    ▀▀▄     ~/dev/agent-msg
  ▄▀▀      ▀▀▄`

// An idle agy pane whose conversation scrollback quotes trust wording, spinners, tips,
// and Claude Code chrome. Anchored parsing must keep it detected as agy StateIdle.
const agyIdleWithPoisonedScrollback = `  Do you trust the contents of this project?
  ↑/↓ Navigate · enter Select · esc Skip
  Requesting permission for: rm -rf /tmp/foo
  ⣷  Generating...
  └ Tip: press tab to amend
  5h:9%(3h10m) wk:31%(2d20h) | ctx:14%
  ⏵⏵ bypass permissions on (shift+tab to cycle)
  Enter to select · ↑/↓ to navigate · Esc to cancel

  Done analyzing the fixtures.

────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (High)] │ 5h: 15% (resets in 1h 47m) │ Weekly: 13% (resets in 5d 3h 51m) │ Context: 20.1%`

func TestAgyObserveStates(t *testing.T) {
	tests := []struct {
		name       string
		capture    string
		wantState  State
		wantPrompt string
	}{
		{"idle clean", agyIdlePane, StateIdle, ""},
		{"idle auto mode placeholder", agyAutoModeIdlePane, StateIdle, ""},
		{"idle plan mode placeholder", agyPlanModeIdlePane, StateIdle, ""},
		{"idle accept-edits placeholder", agyAcceptEditsModeIdlePane, StateIdle, ""},
		{"idle with poisoned scrollback", agyIdleWithPoisonedScrollback, StateIdle, ""},
		{"typing single line", agyTypingPane, StateTyping, "ping me when it is done"},
		{"typing slash autocomplete", agySlashAutocompletePane, StateTyping, "/model"},
		{"processing 1.2.0", agyProcessingPane, StateProcessing, ""},
		{"processing 1.5.25 with tab-to-amend tip", agyProcessingWithTabToAmendTip, StateProcessing, ""},
		{"processing 1.5.25 without statusline", agyProcessingWithTabToAmendTipNoStatusline, StateProcessing, ""},
		{"processing 1.5.25 with steps checklist", agyProcessingWithStepsChecklist, StateProcessing, ""},
		{"approval workspace trust", agyTrustPane, StateApproval, ""},
		{"approval command permission", agyCommandPermissionPane, StateApproval, ""},
		{"modal question picker", agyModalPane, StateModal, ""},
		{"modal fenced picker", agyFencedPickerPane, StateModal, ""},
		{"modal /model below prompt box", agyModelOverlayPane, StateModal, ""},
		{"modal /config below prompt box", agyConfigOverlayPane, StateModal, ""},
		{"modal /usage scrollable overlay", agyUsageOverlayPane, StateModal, ""},
		{"booting banner only", agyBannerOnlyPane, StateUnknown, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obs, ok := agy.Observe(tt.capture)
			if !ok {
				t.Fatalf("Observe() ok = false, want true")
			}
			if obs.State != tt.wantState {
				t.Errorf("Observe.State = %v, want %v", obs.State, tt.wantState)
			}
			if obs.Prompt != tt.wantPrompt {
				t.Errorf("Observe.Prompt = %q, want %q", obs.Prompt, tt.wantPrompt)
			}
		})
	}
}

func TestAgyObserveRejectsNonAgyPanes(t *testing.T) {
	for name, capture := range map[string]string{
		"claude code idle": idlePane,
		"claude approval":  approvalPane,
		"claude picker":    questionPickerPane,
		"bare shell":       "$ ls -la\ntotal 48\n$ ",
		"quoted prose":     "On Tue, someone wrote:\n> the deploy went out\n> nothing broke",
		"empty":            "",
	} {
		if obs, ok := agy.Observe(capture); ok {
			t.Errorf("Observe(%s) = (%v, true), want false", name, obs.State)
		}
	}
}

func TestAgyMultilineAndIndentedRuleInPromptBox(t *testing.T) {
	obs, ok := agy.Observe(agyMultilinePromptPane)
	if !ok || obs.State != StateTyping {
		t.Fatalf("Observe = (%v, %v), want (typing, true)", obs.State, ok)
	}
	for _, want := range []string{
		"[CoS P0 Alert] Target: cos:0.0",
		"from: com.cos.watcher (daemon)",
		"Entity: pipeline:107454",
		"Reason: human waiting",
	} {
		if !obs.Contains(want) {
			t.Errorf("obs.Contains(%q) = false; prompt=%q", want, obs.Prompt)
		}
	}

	// An indented horizontal rule inside a pasted message must not close the box early.
	withIndentedRule := "────────────────────────────────────────────────────────────────────────\n" +
		"> Header line\n" +
		"  ────────────────────────\n" +
		"  Footer line\n" +
		"────────────────────────────────────────────────────────────────────────"
	obs, ok = agy.Observe(withIndentedRule)
	if !ok || obs.State != StateTyping {
		t.Fatalf("indented rule broke box parsing: (%v, %v)", obs.State, ok)
	}
	if !obs.Contains("Header line") || !obs.Contains("Footer line") {
		t.Errorf("prompt truncated at indented rule: %q", obs.Prompt)
	}
}

func TestAgyScrolledPromptMatchesFullMessageTail(t *testing.T) {
	obs, ok := agy.Observe(agyScrolledPromptPane)
	if !ok || obs.State != StateTyping {
		t.Fatalf("Observe(scrolled) = (%v, %v), want (typing, true)", obs.State, ok)
	}
	fullMessage := strings.Join([]string{
		"Line 01: scrolled out of view",
		"Line 05: also scrolled out of view",
		"Line 06: The quick brown fox jumps over the lazy dog repeatedly to exceed five hundred characters.",
		"Line 07: The quick brown fox jumps over the lazy dog repeatedly to exceed five hundred characters.",
		"Line 08: extra text",
		"Line 09: extra text",
	}, "\n")
	if !obs.Contains(fullMessage) {
		t.Errorf("scrolled prompt did not match full message tail; tail=%q", obs.scrolledTail)
	}
	if obs.Contains("unrelated message that never landed") {
		t.Error("scrolled prompt matched unrelated message")
	}
}

func TestAgySamePromptBufferDetectsBlankRowRemoval(t *testing.T) {
	afterFirstClear := "────────────────────────────────────────────────────────────────────────\n" +
		"> line one\n" +
		"  line two\n" +
		"\n" +
		"────────────────────────────────────────────────────────────────────────"
	afterSecondClear := "────────────────────────────────────────────────────────────────────────\n" +
		"> line one\n" +
		"  line two\n" +
		"────────────────────────────────────────────────────────────────────────"

	obs1, ok1 := agy.Observe(afterFirstClear)
	obs2, ok2 := agy.Observe(afterSecondClear)
	if !ok1 || !ok2 {
		t.Fatalf("Observe failed: ok1=%v ok2=%v", ok1, ok2)
	}
	if obs1.Prompt != obs2.Prompt {
		t.Fatalf("test setup expected identical trimmed prompts, got %q vs %q", obs1.Prompt, obs2.Prompt)
	}
	if obs1.SamePromptBuffer(obs2) {
		t.Error("SamePromptBuffer reported equal after C-u removed a blank row; clear loop would stop early")
	}
}

func TestInputModeAcrossProfiles(t *testing.T) {
	longSingle := strings.Repeat("a", pasteThreshold+10)
	longMulti := strings.Repeat("a", pasteThreshold+10) + "\nsecond line"

	if got := agy.InputMode("hello"); got != InputKeys {
		t.Errorf("agy short single-line = %v, want InputKeys", got)
	}
	if got := agy.InputMode("line1\nline2"); got != InputBracketedPaste {
		t.Errorf("agy short multi-line = %v, want InputBracketedPaste", got)
	}
	if got := agy.InputMode(longMulti); got != InputBracketedPaste {
		t.Errorf("agy long multi-line = %v, want InputBracketedPaste", got)
	}
	if got := agy.InputMode(longSingle); got != InputBracketedPaste {
		t.Errorf("agy long single-line = %v, want InputBracketedPaste", got)
	}

	if got := cc.InputMode("line1\nline2"); got != InputKeys {
		t.Errorf("claude-code short multi-line = %v, want InputKeys", got)
	}
	if got := cc.InputMode(longSingle); got != InputPaste {
		t.Errorf("claude-code long message = %v, want InputPaste", got)
	}
}

func TestAgyKeys(t *testing.T) {
	keys := agy.ClearInputKeys()
	if len(keys) != 2 || keys[0] != tmux.KeyClearLine || keys[1] != tmux.KeyClearLine {
		t.Errorf("ClearInputKeys() = %v, want [C-u C-u]", keys)
	}
	if keys := agy.SubmitKeys(); len(keys) != 1 || keys[0] != tmux.KeyEnter {
		t.Errorf("SubmitKeys() = %v, want [Enter]", keys)
	}
}

func TestRegistrySeparatesClaudeCodeAndAgyCleanly(t *testing.T) {
	r := NewRegistry()

	tests := []struct {
		name      string
		capture   string
		wantTUI   string
		wantState State
	}{
		{"claude idle", idlePane, "claude-code", StateIdle},
		{"claude approval", approvalPane, "claude-code", StateApproval},
		{"claude picker", askUserQuestionPane, "claude-code", StateModal},
		{"claude discussing agy", "Antigravity CLI\n> 1. Yes\n" + idlePane, "claude-code", StateIdle},
		{"agy idle", agyIdlePane, "agy", StateIdle},
		{"agy auto mode idle", agyAutoModeIdlePane, "agy", StateIdle},
		{"agy processing with tab-to-amend tip", agyProcessingWithTabToAmendTip, "agy", StateProcessing},
		{"agy processing tip without statusline", agyProcessingWithTabToAmendTipNoStatusline, "agy", StateProcessing},
		{"agy command permission", agyCommandPermissionPane, "agy", StateApproval},
		{"agy trust dialog", agyTrustPane, "agy", StateApproval},
		{"agy /model overlay", agyModelOverlayPane, "agy", StateModal},
		{"agy idle with poisoned scrollback", agyIdleWithPoisonedScrollback, "agy", StateIdle},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prof, obs := r.Detect(tt.capture)
			if prof == nil {
				t.Fatalf("Detect() = nil, want %q", tt.wantTUI)
			}
			if prof.Name() != tt.wantTUI {
				t.Errorf("Detect().Name() = %q, want %q (state=%v)", prof.Name(), tt.wantTUI, obs.State)
			}
			if obs.State != tt.wantState {
				t.Errorf("obs.State = %v, want %v", obs.State, tt.wantState)
			}
		})
	}
}

func TestAgyRunningTimer(t *testing.T) {
	const rule = "────────────────────────"
	for _, text := range []string{"", "draft"} {
		frame := rule + "\n> " + text + "\n" + rule + "\n  ● [16:13:40] 1m 15s timer running\n" + rule + "\n[Gemini 4 Neon]"
		p, obs := NewRegistry().Detect(frame)
		if p == nil || p.Name() != "agy" || !obs.State.AcceptsInput() || obs.Prompt != text {
			t.Fatalf("unexpected timer frame %T %+v", p, obs)
		}
	}
}

// Live Antigravity CLI 1.5.29 captures of collapsed paste chips (multi-line and long single-line).
const agyMultilinePasteChipPane = `────────────────────────────────────────────────────────────────────────
> [Pasted text #1 +18 lines]
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 47% (resets in 3h 8m) │ Weekly: 79% (resets in 1d 0h 44m) │ Context: 0.0%`

const agyCharCountPasteChipPane = `────────────────────────────────────────────────────────────────────────
> [Pasted text #2 1200 chars]
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (XHigh)] │ 5h: 47% (resets in 3h 8m) │ Weekly: 79% (resets in 1d 0h 44m) │ Context: 0.0%`

func TestAgyPasteChipCountsAsThePastedMessage(t *testing.T) {
	for name, frame := range map[string]string{
		"line count chip": agyMultilinePasteChipPane,
		"char count chip": agyCharCountPasteChipPane,
	} {
		t.Run(name, func(t *testing.T) {
			obs, ok := agy.Observe(frame)
			if !ok {
				t.Fatalf("Observe() ok = false, want true")
			}
			if obs.State != StateTyping {
				t.Errorf("Observe.State = %v, want typing", obs.State)
			}
			if !obs.HasPasteChip() {
				t.Errorf("HasPasteChip() = false, want true")
			}
			if !obs.Contains("a long multi-line message that agy collapsed") {
				t.Errorf("Contains() = false for paste chip, want true")
			}
		})
	}
	empty, _ := agy.Observe(agyIdlePane)
	if empty.HasPasteChip() || empty.Contains("a long multi-line message") {
		t.Errorf("empty prompt reported paste chip or Contains() = true")
	}
}

// Live Antigravity CLI 1.5.29 capture while a background command runs between turns.
const agyBackgroundJobIdlePane = `  Waiting on make test-cljs-emr (task-393) to complete Ticket 02.

────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────
  ● [19:41:26] cd /work/repo && make test-cljs-emr running
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (High)] │ 5h: 23% (resets in 3h 13m) │ Weekly: 73% (resets in 1d 0h 49m) │ Context: 47.0%`

// Live Antigravity CLI 1.5.29 capture while actively processing with a background job tray.
const agyBackgroundJobProcessingPane = `⣽  Running command...
────────────────────────────────────────────────────────────────────────
> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)
────────────────────────────────────────────────────────────────────────
  ● [20:38:49] make -C ~/dev/agent-msg test 2>&1 | tail -n 30 running
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (High)] │ 5h: 46% (resets in 3h 9m) │ Weekly: 79% (resets in 1d 0h 45m)`

const agyMultipleBackgroundJobsPane = `────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────
  ● [19:41:26] make test-cljs-emr running
  ● [19:42:01] 5m timer running
────────────────────────────────────────────────────────────────────────
[Gemini 4 Neon (High)] │ 5h: 23% (resets in 3h 13m)`

func TestAgyObserveBackgroundJobTray(t *testing.T) {
	tests := []struct {
		name      string
		capture   string
		wantState State
	}{
		{"idle with background command", agyBackgroundJobIdlePane, StateIdle},
		{"processing with background command", agyBackgroundJobProcessingPane, StateProcessing},
		{"idle with multiple tray rows", agyMultipleBackgroundJobsPane, StateIdle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prof, obs := NewRegistry().Detect(tt.capture)
			if prof == nil || prof.Name() != "agy" {
				t.Fatalf("Detect() = %v, want agy", prof)
			}
			if obs.State != tt.wantState {
				t.Errorf("obs.State = %v, want %v", obs.State, tt.wantState)
			}
		})
	}

	// An unclosed tray or arbitrary non-tray rows below the prompt box must not match.
	unclosedTray := "────────────────────────────────────────────────────────────────────────\n" +
		">\n" +
		"────────────────────────────────────────────────────────────────────────\n" +
		"  ● [19:41:26] make test running\n" +
		"extra line 1\n" +
		"extra line 2\n" +
		"extra line 3"
	if _, ok := agy.Observe(unclosedTray); ok {
		t.Error("Observe() accepted an unclosed background job tray with trailing lines")
	}
}
