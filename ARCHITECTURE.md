# Architecture

## Overview

agent-msg is a CLI tool that sends messages between AI agent TUIs running in tmux panes. It detects TUI state via `tmux capture-pane`, injects text via `tmux send-keys`, and verifies delivery.

## Package Structure

```
cmd/                    CLI layer (cobra commands)
  root.go               Root command, global flags, default-to-send
  send.go               Send command — orchestrates messenger.Send()
  list.go               List command — pane discovery and state display

internal/
  tmux/                 tmux interaction layer (side effects)
    executor.go         Executor interface for mocking
    pane.go             capture-pane, send-keys, list-panes, current-pane
    target.go           Target validation and resolution

  profile/              TUI detection and state parsing (pure logic)
    profile.go          TUIProfile interface + State enum
    claudecode.go       Claude Code profile (state detection, prompt parsing)
    codex.go            Codex stub profile
    registry.go         Auto-detect which profile matches a pane

  messenger/            Message delivery state machine
    messenger.go        Send() orchestrator, decomposed into pipeline steps
    typing.go           Typing detection and lull waiting
    verify.go           Buffer and delivery verification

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
      → clearInput: Escape key if prompt has content
      → typeMessage: send-keys -l with formatted message
      → verifyAndSubmit: confirm in buffer (5 retries), Enter, confirm delivered
  → restorePrompt: re-type saved content
```

## TUI Profile System

Each TUI type implements `TUIProfile`:
- `DetectTUI(capture)` — is this pane running this TUI?
- `DetectState(capture)` — idle/typing/processing/approval
- `ParsePromptContent(capture)` — extract user text from prompt area
- `ClearInputKeys()` / `SubmitKeys()` — key sequences for the TUI

Claude Code detection uses:
- Usage stats line: `\d+h:\d+%\(` pattern
- Permission indicators: `⏵` character
- Prompt character: `❯` between separator lines (`─{10,}`)
- Processing: `·.*\(running\)` on the status line
- Approval: `Allow`/`(y)`/`(n)` patterns without `❯` in prompt area

## Testability

All tmux commands go through an `Executor` interface. Tests inject mock executors.
Profile detection and state parsing are pure functions — string in, result out.
Messenger functions accept `CaptureFunc` closures instead of target strings.
