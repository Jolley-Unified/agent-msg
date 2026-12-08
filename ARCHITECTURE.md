# Architecture

## Overview

agent-msg is a CLI tool that sends messages between AI agent TUIs running in tmux panes. It detects TUI state via `tmux capture-pane`, injects text via `tmux send-keys`, and verifies delivery.

## Package Structure

```
cmd/                    CLI layer (cobra commands)
  root.go               Root command, global flags, default-to-send
  send.go               Send command — orchestrates messenger.Send()
  answer.go             Answer command — orchestrates answerer.Answer()
  list.go               List command — pane discovery and state display

internal/
  tmux/                 tmux interaction layer (side effects)
    executor.go         Executor interface for mocking
    pane.go             capture-pane, send-keys, list-panes, current-pane
    target.go           Target validation and resolution

  target/               Target discovery, fuzzy suggestion, and unified resolution
    discover.go         Scan tmux panes + standalone peer sessions (Claude Desktop)
    suggest.go          Closest-match ranking for missing targets (no top-N cap)
    resolve.go          Resolve -t / --self / --pid / --session-id to pane or peer session

  profile/              TUI detection, state parsing, and input policy (pure logic)
    profile.go          TUIProfile interface, State, InputMode, Observation
    frame.go            Bottom-anchored viewport slicing and whitespace normalization
    claudecode.go       Claude Code profile (bottom-chrome detection, prompt parsing, paste chip)
    agy.go              Antigravity CLI profile (fenced box, overlays, scrolled tail, bracketed paste)
    codex.go            Codex stub profile
    registry.go         Auto-detect which profile matches a pane

  messenger/            Message delivery state machine
    messenger.go        Send() orchestrator, decomposed into pipeline steps
    typing.go           Typing detection and lull waiting
    verify.go           Buffer and delivery verification

  modal/                AskUserQuestion picker parsing (pure)
    askquestion.go      Classify a frame, read the question, match an option by text

  answerer/             Modal answer state machine
    answer.go           Answer() orchestrator: classify, plan, refuse
    keys.go             The keystroke sequence, and what it re-reads between presses
    outcome.go          Refused / aborted / timeout classification for the event log

  format/               Message formatting (pure)
    message.go          Header + respond instructions
```

## State Machine

```
agent-msg -t target "msg"
  → resolveAndDetect: validate target, capture, detect TUI profile
  → waitUntilReady: poll until idle/typing (refuse approval, wait on processing)
  → handleTypingLull: detect typing, wait 2s of stability
  → captureAndFormat: save prompt content, build formatted message
  → [dry-run exits here]
  → injectAndVerify:
      → clearInput: C-u until the prompt is empty (one press per visual line)
      → typeMessage: send-keys -l with formatted message
      → verifyAndSubmit: confirm in buffer (up to 5s), Enter, confirm delivered
        (not in buffer → clear until empty, type once more; failure after Enter is never retyped)
  → restorePrompt: re-type saved content
```

## Answer State Machine

```
agent-msg answer -t target "Option" --note "..."
  → resolveAndClassify: validate target, require the registry to say "input needed",
                        require the frame's footer to say question picker
  → planAnswer: match the option by TEXT — joining labels the preview column wrapped —
                refuse if a note was given and the picker has no note field
  → [dry-run exits here — nothing has been pressed]
  → AcquireTargetLock (shared with send: same pane, same convention)
  → deliver:
      → confirmUnchanged: re-read, abort if the fingerprint moved
      → focusTarget: one arrow press at a time, re-reading between
      → attachNote: n → type → verify on screen → Esc → verify the note survived
                    (failure here clears the field and aborts; Enter is never reached)
      → confirmReadyToCommit: re-read once more, and assert the cursor is still on
                              the matched option — the fingerprint ignores the cursor,
                              so this is the only check a human moving it would trip
      → submit: Enter — the only irreversible press
      → confirmLanded: the picker closed AND the transcript shows one MORE answer
                       naming the option than it did before Enter
```

Every refusal happens before a keystroke. Every abort happens before Enter.

### Why two signals

Neither the screen nor the registry is sufficient alone, and they fail differently:

| Dialog | Footer | Registry `waitingFor` |
|---|---|---|
| AskUserQuestion picker | `Enter to select · ↑/↓ to navigate · …` | `input needed` |
| Permission prompt | `Esc to cancel · Tab to amend · ctrl+e to explain` | `permission prompt` |
| `/model` | `Enter to set as default · s to use this session only · …` | `dialog open` |
| Rewind menu | its own | *(reports idle)* |

Classification reads the frame's **last non-empty line** rather than scanning the whole
capture. A dialog owns that line and scrollback cannot reach it — which is the failure
mode `profile`'s whole-capture approval regex has had twice, where an agent's own prose
matched and a pane spent days refusing sends over it.

`internal/modal` deliberately does not reuse `profile.extractPromptArea` or its state
regexes. Those answer "may anything be typed here?" and answer it loosely on purpose, so
an ambiguous frame degrades toward refusing. This needs the opposite: a positive
identification, where an ambiguous frame is not answerable at all.

## TUI Profile System

Each TUI type implements `TUIProfile`:
- `Name()` — profile identifier (`claude-code`, `agy`, `codex`)
- `Observe(capture)` — parse one frame into an `Observation` (state, prompt text, raw prompt layout, paste chip / scrolled tail) and report whether the frame belongs to this TUI
- `InputMode(text)` — choose `InputKeys`, `InputPaste`, or `InputBracketedPaste` for both new sends and prompt restores
- `ClearInputKeys()` / `SubmitKeys()` — key sequences for the TUI

`Observation.Contains(expected)` absorbs TUI-specific prompt renderings (Claude Code's `[Pasted text #N]` chip and agy's `↑ N more lines` scrolled tail), so `messenger` has one injection path and one verification path. `Observation.SamePromptBuffer` compares the raw prompt box so multi-line clears that remove a blank row do not stop early.

Both profiles anchor chrome checks at the bottom of the viewport so conversation scrollback or another TUI's mid-turn tips cannot steal detection or poison state.

## Testability

All tmux commands go through an `Executor` interface. Tests inject mock executors.
Profile detection and state parsing are pure functions — string in, result out.
Messenger functions accept `CaptureFunc` closures instead of target strings.
