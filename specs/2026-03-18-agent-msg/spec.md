# Spec: agent-msg — Inter-Agent Messaging CLI

**Status:** approved
**Created:** 2026-03-18
**Approved:** 2026-03-18

## User Story

As a developer running multiple AI agent sessions in tmux, I want to send messages between agent TUIs (Claude Code, Codex, Gemini, etc.) so that agents can coordinate work, share findings, and request responses from each other without me manually copy-pasting between sessions.

## Design

### Current State

We run 5-10 Claude Code instances in tmux sessions simultaneously. Communication between agents is manual — Jolley copies output from one session and pastes it into another. The fleet uses tmux `send-keys` for orchestration (per existing mission-control patterns), but there's no standalone tool for agent-to-agent messaging.

Each agent TUI (Claude Code, Codex, etc.) has its own input model — a full-screen terminal UI with a text input area, not a shell readline buffer. Messages must be injected into this TUI input, which requires understanding the TUI's state (idle, processing, waiting for approval) and handling the input buffer carefully.

The core challenge: programmatic injection into a TUI input field is inherently flaky. The tool must detect state, handle race conditions with user typing, confirm delivery, and be transparent about failures.

### Decisions

#### Decision: Go + cobra for implementation
- **Chosen:** Go with cobra CLI framework
- **Alternatives:** Bash script (fast prototype, poor state management), Babashka (Clojure ecosystem, less natural for system tooling)
- **Why:** Matches fnopsgo ops tooling patterns. Static binary, good concurrency primitives for polling/timing, cobra gives us a mature CLI framework. The state detection and timing logic needs real control flow, not shell scripting.

#### Decision: Capture + clear + inject + restore for prompt handling
- **Chosen:** When target pane has text in the prompt, capture it via `capture-pane`, clear with Escape, inject message via `send-keys`, submit with Enter, then re-type saved content via `send-keys`
- **Alternatives:** Clipboard-based (`tmux set-buffer` + `paste-buffer` — may not work with TUI input components), Wait-for-empty-only (simpler but can't send if user has text in buffer)
- **Why:** Most reliable approach. User sees a brief visual flash but content is preserved. The TUI input component accepts `send-keys` keystrokes just like real typing. Escape reliably clears the CC input field.

#### Decision: Generic TUI profile system with Claude Code as reference
- **Chosen:** Pluggable profile interface where each TUI type defines its own state detection patterns, input clearing sequence, submit sequence, and prompt parsing
- **Alternatives:** Claude Code only (faster v1), Claude Code + Codex (validates extensibility with two implementations)
- **Why:** The profile system is small and the abstraction is clear — each TUI has: detect-state, parse-prompt-content, clear-input, submit-input patterns. Claude Code ships as the reference. Codex and Gemini get stub profiles that can be filled in.

#### Decision: Standalone binary in ~/dev/agent-msg/
- **Chosen:** Own repo, own binary
- **Alternatives:** Subcommand in fnopsgo
- **Why:** General-purpose tool, not Firenote/UH-specific. Clean separation. Can be installed anywhere.

#### Decision: tmux target addressing via session:window.pane notation
- **Chosen:** Use standard tmux target notation (`session-name:window.pane`) as the addressing scheme
- **Alternatives:** Custom naming (agent names, aliases), Auto-discovery (scan all panes)
- **Why:** tmux notation is already how we reference panes. No translation layer needed. `tmux list-panes -a` gives us discovery for free.

### Artifacts

```
Message Send Flow (state machine):

  agent-msg -t target:0.0 "hello"
           |
           v
  +------------------+
  | Resolve target   |-- target not found --> ERROR
  +------------------+
           |
           v
  +------------------+
  | Detect TUI type  |-- unknown TUI --> ERROR
  +------------------+
           |
           v
  +------------------+     +------------------+
  | Check pane state |---->| Wait for idle    |
  +------------------+     | (poll + timeout) |
    |   |   |              +------------------+
    |   |   |                      |
    |   |   +-- approval state --> ERROR (refuse)
    |   +------ processing ------> wait/retry
    +---------- idle -----------+
                                |
           +--------------------+
           v
  +------------------+
  | Detect typing    |-- typing active --> wait
  | (lull detection) |     for lull (poll)
  +------------------+
           |
           v (idle or lull detected)
  +------------------+
  | Capture prompt   |-- has content --> save it
  | content          |-- empty -------> skip save
  +------------------+
           |
           v
  +------------------+
  | Clear input      | (Escape key)
  +------------------+
           |
           v
  +------------------+
  | Inject message   | (send-keys with header)
  +------------------+
           |
           v
  +------------------+
  | Verify in buffer |-- not found --> retry/ERROR
  +------------------+
           |
           v
  +------------------+
  | Submit (Enter)   |
  +------------------+
           |
           v
  +------------------+
  | Verify delivery  |-- not delivered --> ERROR
  +------------------+
           |
           v
  +------------------+
  | Restore saved    | (re-type original content)
  | prompt content   |
  +------------------+
           |
           v
        SUCCESS
```

```
TUI Profile Interface:

  +------------------+
  | TUIProfile       |
  |------------------|
  | Name() string    |
  | DetectTUI()      | -- can this pane run this profile?
  | DetectState()    | -- idle/processing/approval/typing
  | ParsePrompt()    | -- extract current prompt text
  | ClearInput()     | -- key sequence to clear input
  | SubmitInput()    | -- key sequence to submit
  | VerifyDelivery() | -- check message was accepted
  +------------------+
        ^         ^
        |         |
  +----------+ +----------+
  | Claude   | | Codex    |
  | Code     | | (stub)   |
  +----------+ +----------+
```

```
Message Format:

  [source:window.pane -> target:window.pane] <message body>

  With --respond flag:
  [source:window.pane -> target:window.pane] <message body>

  (source:window.pane has requested a response. Respond with:
  `agent-msg -t source:window.pane <your response>`)
```

### Claude Code capture-pane Patterns

These are the exact patterns observed from `tmux capture-pane -p -t <target>` against live Claude Code v2.1.78 sessions. The implementing agent MUST use these for state detection in the Claude Code profile.

**TUI anatomy (bottom of pane, lines numbered from bottom):**
```
line -5:  ─────────────────────────── (top separator)
line -4:  ❯ [user input text here]    (prompt line, may wrap to multiple lines)
line -3:  ─────────────────────────── (bottom separator)
line -2:    5h:13%(4h0m) wk:39%(4h0m) | ctx:6%   (usage stats)
line -1:    ⏵⏵ bypass permissions on (shift+tab to cycle)  (permission mode)
```

**State: IDLE (ready for input, empty prompt)**
- The `❯` character (UTF-8: `e2 9d af`) followed by non-breaking space (`c2 a0`) appears on a line between two separator lines (lines of `─` characters).
- No text after the `❯ `.
- Detection: find last two lines matching `^─{10,}$`. The line between them starts with `❯` and contains only whitespace after it.
```
──────────────────────────────
❯
──────────────────────────────
  5h:13%(2h40m) wk:33%(1d16h) | ctx:6%
  ⏵⏵ bypass permissions on (shift+tab to cycle)
```

**State: IDLE WITH USER TEXT (user has typed but not submitted)**
- Same structure but text appears after `❯ ` and may wrap to multiple lines between the separators.
- The `>` character prefixes quoted previous messages (CC's quote feature), not to be confused with user input.
- User input text follows directly after `❯ ` on the first prompt line.
```
──────────────────────────────
❯ I was typing something here
──────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)
```

Multi-line user input (wraps within the prompt area):
```
──────────────────────────────
❯ > Previous quoted text from the agent

  Currently I'm typing a long response that wraps
  to multiple lines in the prompt area
──────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)
```

**State: PROCESSING (agent is generating output)**
- The `❯` prompt IS still visible at the bottom (CC keeps the input area rendered).
- The status line shows agent activity indicators like "running" or agent names with "(running)".
- Content above the prompt area is actively changing (spinner characters, streaming text).
- Detection: check the permission/status line for activity indicators like `(running)`, `local agents`, task spinner text, or the `⏺` streaming indicator in recent output lines above the prompt.
```
⏺ Bash(tmux capture-pane -p ...)
  ⎿  Running…

──────────────────────────────
❯
──────────────────────────────
  5h:14%(3h58m) wk:39%(3h58m) | ctx:7%
  ⏵⏵ bypass permissions on · Research tmux APIs (running)
```

Key distinction from idle: the status/permission line contains `(running)` or agent activity text after a `·` separator. An idle pane shows only the permission mode without `·` activity.

**State: APPROVAL (waiting for tool/plan approval)**
- The `❯` prompt is NOT visible in the prompt area.
- Instead, the prompt area between separators contains approval text.
- Look for patterns: `Allow`, `(y)`, `(n)`, `Yes`, `No`, `approve`, `deny` in the lines between the last two separators.
- Also: `Do you want to proceed?`, `Accept`, `Reject`.
- CRITICAL: Never inject text when this state is detected — keystrokes would approve/deny the action.
```
──────────────────────────────
  Allow Bash(rm -rf /tmp/test)?
  (y) Yes  (n) No  (a) Always allow  (d) Always deny
──────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:12%
  ⏵ default permissions (shift+tab to cycle)
```

**TUI Detection (is this pane Claude Code?)**
- Look for the `❯` prompt character OR the CC-specific status line pattern: `\d+h:\d+%\(.*\) wk:\d+%`.
- Also look for `⏵⏵` or `⏵` permission mode indicators.
- The presence of the usage stats line (`Xh:Y%(...)  wk:Z%(...)  | ctx:W%`) is unique to Claude Code.

**Source pane detection:**
- Use: `tmux display-message -p '#{session_name}:#{window_index}.#{pane_index}'`
- This returns the current pane's address in the standard tmux notation.

## Scope

This task delivers:
- A Go CLI binary `agent-msg` with cobra
- `send` command (default) — send a message to a target tmux pane
- TUI profile interface with Claude Code reference implementation
- State detection: idle, processing, approval-wait, typing
- Typing lull detection (compare captures over short intervals)
- Prompt content save and restore
- Message header formatting with source/target addressing
- `--respond` / `-r` flag for response instructions
- Delivery verification (message appears in prompt buffer before submit)
- `--timeout` flag for max wait time (default 30s)
- `--dry-run` flag to show what would happen without injecting
- `--verbose` / `-v` flag for debug output
- `list` command — list all panes with detected TUI type and state
- Codex TUI stub profile (detection only, no implementation)

Anything not listed here is out of scope for this task.

## Acceptance Criteria

### AC-1: Send a message to an idle Claude Code pane

**Test:** `test-send-idle-pane`
- **Given:** A tmux pane running Claude Code in idle state (❯ prompt visible, no text in buffer)
- **When:** `agent-msg -t session:0.0 "hello from another agent"`
- **Then:** The message `[source:w.p -> session:0.0] hello from another agent` appears in the target pane's conversation, and the CLI exits 0
- **Proves:** Basic message injection works end-to-end — the tool can detect idle state, inject text, submit, and verify delivery.

### AC-2: Message includes correct header format

**Test:** `test-message-header`
- **Given:** Source pane is `agent-msg:0.0`, target pane is `memory:0.0`
- **When:** `agent-msg -t memory:0.0 "test message"`
- **Then:** The injected text starts with `[agent-msg:0.0 -> memory:0.0]` followed by the message body
- **Proves:** Header formatting correctly identifies source and target using tmux addressing.

### AC-3: Respond flag appends response instructions

**Test:** `test-respond-flag`
- **Given:** Source pane is `agent-msg:0.0`, target pane is `memory:0.0`
- **When:** `agent-msg -t memory:0.0 -r "please share your status"`
- **Then:** The injected message includes both the body and a response instruction block: `(agent-msg:0.0 has requested a response. Respond with: \`agent-msg -t agent-msg:0.0 <your response>\`)`
- **Proves:** The respond flag correctly appends actionable instructions the receiving agent can execute.

### AC-4: Save and restore prompt content

**Test:** `test-save-restore-prompt`
- **Given:** Target pane has "I was typing something" in the prompt buffer
- **When:** `agent-msg -t session:0.0 "urgent message"`
- **Then:** After the message is delivered, "I was typing something" is restored in the target's prompt buffer
- **Proves:** The capture-clear-inject-restore cycle preserves the user's in-progress text.

### AC-5: Refuse to send to pane in approval state

**Test:** `test-refuse-approval-state`
- **Given:** Target pane is showing a tool approval prompt (e.g., "Allow Bash? (y/n)")
- **When:** `agent-msg -t session:0.0 "message"`
- **Then:** CLI exits non-zero with error: "target pane is in approval state, refusing to inject (would accidentally approve/deny)"
- **Proves:** Safety check prevents accidental interaction with approval prompts.

### AC-6: Wait for processing pane to become idle

**Test:** `test-wait-for-idle`
- **Given:** Target pane is processing (agent is generating output, no prompt visible)
- **When:** `agent-msg -t session:0.0 --timeout 30 "message"`
- **Then:** CLI polls until the pane transitions to idle, then delivers the message. If timeout expires, exits non-zero with "timed out waiting for idle state"
- **Proves:** The tool can detect processing state and wait for idle transition, with timeout protection.

### AC-7: Detect typing and wait for lull

**Test:** `test-typing-lull-detection`
- **Given:** User is actively typing in the target pane (prompt content changing between captures)
- **When:** `agent-msg -t session:0.0 "message"`
- **Then:** CLI waits until prompt content is stable for 2 seconds (fixed threshold), then proceeds with save-inject-restore
- **Proves:** Typing detection prevents message injection mid-keystroke, and lull detection correctly identifies when typing has paused.

### AC-8: List command shows pane states

**Test:** `test-list-command`
- **Given:** Multiple tmux panes running different TUIs
- **When:** `agent-msg list`
- **Then:** Output shows each pane with: address, detected TUI type (or "unknown"), and current state (idle/processing/approval/typing)
- **Proves:** Discovery and state detection work across all visible panes.

### AC-9: Dry run shows plan without injecting

**Test:** `test-dry-run`
- **Given:** Target pane is idle
- **When:** `agent-msg -t session:0.0 --dry-run "test message"`
- **Then:** CLI outputs what it would do (target state, message content, whether prompt content would be saved) but does NOT inject any text. Target pane is unchanged.
- **Proves:** Dry run allows inspection of the tool's plan without side effects.

### AC-10: Delivery verification detects failure

**Test:** `test-delivery-verification`
- **Given:** A unit test using a mock tmux executor where `CapturePaneContent` returns prompt area content that does NOT contain the injected message text after `SendKeys` is called (simulating a failed injection — e.g., the text was swallowed or the pane state changed)
- **When:** The `VerifyInBuffer` function is called with the expected message text
- **Then:** `VerifyInBuffer` returns `false` and the messenger's Send flow exits with a non-zero error: "message not found in prompt buffer after injection"
- **Proves:** The verification layer detects when injected text doesn't appear in the prompt, rather than blindly submitting. This is tested at the unit level with a mock executor, not as an integration test (since reliably creating a real injection failure is non-deterministic).

## User Journey

1. User runs `agent-msg list` → sees all tmux panes with their TUI types and states
2. User runs `agent-msg -t memory:0.0 "what's the status of the memory server?"` → message is delivered to the memory session's Claude Code instance
3. The receiving agent sees: `[agent-msg:0.0 -> memory:0.0] what's the status of the memory server?`
4. User runs `agent-msg -t memory:0.0 -r "what's the status of the memory server?"` → same message but with response instructions appended
5. The receiving agent sees the response instruction and can use `agent-msg -t agent-msg:0.0 "server is healthy, all services running"` to reply
6. User runs `agent-msg -t skunkworks:0.0 --dry-run "test"` → sees the plan without any injection
7. User has text in the target prompt, runs `agent-msg -t code-intel:0.0 "check this"` → text is saved, message delivered, original text restored
8. User tries to send to a pane in approval state → gets a clear refusal error

## Approach Constraints

- Use `tmux capture-pane -p -t <target>` for all state detection — this is the only reliable way to read TUI output.
- Use `tmux send-keys -t <target> -l "<text>"` for literal text injection (the `-l` flag prevents interpreting special keys).
- Use `tmux send-keys -t <target> Enter` for submit (without `-l` so Enter is interpreted as a key).
- Use `tmux send-keys -t <target> Escape` for clearing CC input (without `-l`).
- Poll intervals for state detection: 200ms for typing detection, 500ms for state transitions.
- Typing lull threshold: 2 seconds of stable prompt content.
- Default timeout: 30 seconds.
- All tmux interactions must use the `-t` flag with explicit target — never assume the current pane.
- Message injection should use `send-keys -l` to handle special characters safely.
- Long message chunking is out of scope for v1. If a message exceeds tmux's send-keys buffer limit (~500 chars per call), the tool should warn and truncate rather than silently fail. A future version can add chunking.

## Dependencies & Impact

### Modified

None — this is a greenfield project.

### New

| File | Purpose |
|------|---------|
| `cmd/root.go` | Cobra root command, global flags |
| `cmd/send.go` | Default send command — orchestrates the message flow |
| `cmd/list.go` | List command — shows panes with TUI types and states |
| `internal/tmux/pane.go` | tmux pane operations: capture, send-keys, list-panes |
| `internal/tmux/target.go` | Target resolution and validation |
| `internal/profile/profile.go` | TUI profile interface definition |
| `internal/profile/claudecode.go` | Claude Code profile: state detection, prompt parsing, input handling |
| `internal/profile/codex.go` | Codex stub profile |
| `internal/profile/registry.go` | Profile registry: auto-detect which profile applies to a pane |
| `internal/messenger/messenger.go` | Core message send state machine |
| `internal/messenger/typing.go` | Typing detection and lull waiting |
| `internal/messenger/verify.go` | Delivery verification |
| `internal/format/message.go` | Message formatting (headers, respond instructions) |
| `go.mod` | Module definition |
| `Makefile` | Build, test, install targets |
| `scripts/test.sh` | Automated test script |

### Downstream Impact

None — new project.

### Refactoring

None identified.

## Documentation Updates

- **CHANGELOG:** N/A — initial release
- **README:** Create README.md with usage, examples, and TUI profile documentation
- **ARCHITECTURE.md:** Create ARCHITECTURE.md describing the state machine, profile system, and tmux interaction model

## Implementation

### Instructions for implementing agent (flat spec)

You are implementing a feature defined by this spec. Follow these rules:

1. Read this entire spec before writing any code.
2. Create a task list from the tasks below. Do not skip tasks. Do not reorder tasks unless dependencies allow it.
3. For each task:
   a. Read the files listed in "Read first" before making changes.
   b. Implement only what "Do" describes. Do not add anything not in this spec.
   c. Verify using the method in "Verify" before marking the task complete.
   d. Create an atomic git commit with the message in "Commit."
4. After all tasks are complete, run the full verification (Tests + Script + Demo) described at the bottom of this spec.
5. If a task cannot be completed as specified, STOP. Do not silently change scope. Flag the issue.

### Coding Principles

Follow the Coding Principles in CLAUDE.md. Pay special attention to:

- **Small functions (5-15 lines).** The state machine in messenger.go will be tempting to write as one big function. Don't. Each state transition is its own function.
- **Three-layer composition.** Atomic: tmux command wrappers. Behavioral: state detection, typing analysis. Public API: Send(), List().
- **Pure where possible.** State detection parsing is pure (string in, state out). tmux interactions are side effects isolated at the edges.
- **No duplication.** The capture-pane call pattern will be used repeatedly — extract it once in `internal/tmux/pane.go`.

### Tasks (flat spec)

#### Task 1: Project scaffold
- **Do:** Initialize Go module, create directory structure, set up cobra root command with global flag `--verbose` (applies to all commands), create Makefile with build/test/install targets. Note: `--timeout` and `--dry-run` are send-specific flags, added in Task 8.
- **Read first:** `~/dev/fnopsgo/go.mod` (for module naming pattern), `~/dev/fnopsgo/cmd/fnops/main.go` (for cobra setup pattern)
- **Modify:** Create `go.mod`, `main.go`, `cmd/root.go`, `Makefile`
- **Verify:** `go build ./...` succeeds, `./agent-msg --help` shows usage
- **Commit:** `feat: project scaffold with cobra root command`
- **Depends on:** none

#### Task 2: tmux pane operations
- **Do:** Implement `internal/tmux/pane.go` with: `CapturePaneContent(target string) (string, error)`, `SendKeys(target, text string, literal bool) error`, `SendKey(target, key string) error`, `ListPanes() ([]PaneInfo, error)`, `CurrentPane() (string, error)`. `CurrentPane()` must use `tmux display-message -p '#{session_name}:#{window_index}.#{pane_index}'` to detect the source pane address. Implement `internal/tmux/target.go` with target validation. All tmux command execution should go through an `Executor` interface to enable mocking in tests.
- **Read first:** None (greenfield)
- **Modify:** Create `internal/tmux/pane.go`, `internal/tmux/target.go`
- **Verify:** Write unit tests that mock exec.Command. `go test ./internal/tmux/...`
- **Commit:** `feat: tmux pane operations and target resolution`
- **Depends on:** Task 1

#### Task 3: TUI profile interface and Claude Code profile
- **Do:** Define `TUIProfile` interface in `internal/profile/profile.go`. Implement Claude Code profile in `claudecode.go` with: state detection (idle, processing, approval, typing), prompt content parsing (extract text between separator lines after ❯), input clearing (Escape key), submit (Enter key). Implement profile registry in `registry.go` that auto-detects TUI type from capture-pane output. Add Codex stub in `codex.go`.
- **Read first:** None (greenfield, but reference the capture-pane patterns documented in this spec)
- **Modify:** Create `internal/profile/profile.go`, `internal/profile/claudecode.go`, `internal/profile/codex.go`, `internal/profile/registry.go`
- **Verify:** Unit tests for state detection parsing with sample capture-pane output. `go test ./internal/profile/...`
- **Commit:** `feat: TUI profile system with Claude Code implementation`
- **Depends on:** Task 2

#### Task 4: Message formatting
- **Do:** Implement `internal/format/message.go` with: `FormatMessage(source, target, body string, respond bool) string`. Header format: `[source -> target] body`. With respond: append response instructions block.
- **Read first:** None
- **Modify:** Create `internal/format/message.go`
- **Verify:** Unit tests for message formatting. `go test ./internal/format/...`
- **Commit:** `feat: message formatting with header and respond instructions`
- **Depends on:** Task 1

#### Task 5: Typing detection and lull waiting
- **Do:** Implement `internal/messenger/typing.go` with: `DetectTyping(target string, profile TUIProfile) (bool, error)` (compares two captures 200ms apart), `WaitForLull(target string, profile TUIProfile, threshold time.Duration) error` (polls until prompt is stable for threshold duration). Uses capture-pane to read prompt content and compares snapshots.
- **Read first:** `internal/tmux/pane.go`, `internal/profile/profile.go`
- **Modify:** Create `internal/messenger/typing.go`
- **Verify:** Unit tests with mocked capture output. `go test ./internal/messenger/...`
- **Commit:** `feat: typing detection and lull waiting`
- **Depends on:** Task 2, Task 3

#### Task 6: Delivery verification
- **Do:** Implement `internal/messenger/verify.go` with two verification functions:
  1. `VerifyInBuffer(target, expectedText string, profile TUIProfile) (bool, error)` — Pre-submit check. Capture pane and confirm the injected message text appears in the prompt area (between separators). This proves send-keys worked before we hit Enter.
  2. `VerifyDelivered(target string, previousPromptContent string, profile TUIProfile) (bool, error)` — Post-submit check. After Enter, poll capture-pane (3 attempts, 500ms apart). Success means: the message text is NO LONGER in the prompt area (it was consumed by the TUI). The prompt should now be either empty (idle) or gone (processing). If the message text is still in the prompt area after all retries, delivery failed. The `previousPromptContent` parameter is the message we injected, used to distinguish "empty because delivered" from "empty because it was already empty."
- **Read first:** `internal/tmux/pane.go`, `internal/profile/profile.go`
- **Modify:** Create `internal/messenger/verify.go`
- **Verify:** Unit tests. `go test ./internal/messenger/...`
- **Commit:** `feat: delivery verification for buffer and submission`
- **Depends on:** Task 2, Task 3

#### Task 7: Core messenger state machine
- **Do:** Implement `internal/messenger/messenger.go` with the `Send(opts SendOptions) error` function that orchestrates the full flow: resolve target → detect TUI → check state → wait for idle → detect typing → wait for lull → capture prompt → clear input → inject message → verify in buffer → submit → verify delivery → restore prompt. Each state transition is a separate function. The state machine respects timeout and logs progress in verbose mode.
- **Read first:** All internal packages
- **Modify:** Create `internal/messenger/messenger.go`
- **Verify:** Integration test with real tmux pane (or well-structured mock). `go test ./internal/messenger/...`
- **Commit:** `feat: core messenger state machine`
- **Depends on:** Task 2, Task 3, Task 4, Task 5, Task 6

#### Task 8: Send command
- **Do:** Implement `cmd/send.go` as the default command. Parses `-t`/`--target` (required), `-r`/`--respond`, `--dry-run`, message body from args. Calls `messenger.Send()`. Handles errors with clear user-facing messages. Dry run prints the plan without executing.
- **Read first:** `cmd/root.go`, `internal/messenger/messenger.go`
- **Modify:** Create `cmd/send.go`, modify `cmd/root.go` to register send as default
- **Verify:** `go build && ./agent-msg -t test:0.0 --dry-run "test"` shows plan
- **Commit:** `feat: send command with dry-run support`
- **Depends on:** Task 7

#### Task 9: List command
- **Do:** Implement `cmd/list.go`. Lists all tmux panes, detects TUI type for each using the profile registry, detects current state, outputs a table with: address, TUI type, state, prompt content preview (truncated).
- **Read first:** `internal/tmux/pane.go`, `internal/profile/registry.go`
- **Modify:** Create `cmd/list.go`
- **Verify:** `go build && ./agent-msg list` shows pane table
- **Commit:** `feat: list command with TUI detection and state display`
- **Depends on:** Task 2, Task 3

#### Task 10: Integration tests and test script
- **Do:** Write integration tests that test against real tmux panes. Test setup: `tmux new-session -d -s agent-msg-test` to create a detached session with a shell prompt. Use this for basic injection tests (send text, verify it appears in capture-pane). For Claude Code-specific tests, use existing CC sessions if available or skip with `t.Skip("no CC pane available")`. Create `scripts/test.sh` that: (1) runs `go test ./... -v -count=1`, (2) creates and tears down test tmux session, (3) reports results. Must complete in <60s. Create README.md with usage examples, installation, and TUI profile docs.
- **Read first:** All source files
- **Modify:** Create test files, `scripts/test.sh`, `README.md`
- **Verify:** `./scripts/test.sh` passes in under 60s
- **Commit:** `feat: integration tests, test script, and README`
- **Depends on:** Task 8, Task 9

## Verification

### Tests

```
go test ./... -v
```

### Automated Test Script

```
./scripts/test.sh
```

### Demo Recording

Video of the feature working from a user's perspective. Terminal demo via VHS.

- **Type:** terminal (VHS)
- **Output:** demos/agent-msg.gif
- **Steps:**
  1. `agent-msg list` — overlay: "Discovery: shows all panes with TUI types and states (AC-8)"
  2. `agent-msg -t memory:0.0 --dry-run "test"` — overlay: "Dry run shows plan without injecting (AC-9)"
  3. `agent-msg -t memory:0.0 "hello from agent-msg"` — overlay: "Basic message send to idle pane (AC-1, AC-2)"
  4. `agent-msg -t memory:0.0 -r "what's your status?"` — overlay: "Respond flag adds response instructions (AC-3)"
  5. Show receiving pane with the message — overlay: "Message delivered with header and response instructions"
  6. Show save/restore with text in prompt — overlay: "Prompt content preserved during injection (AC-4)"
  7. `agent-msg list` after operations — overlay: "Core acceptance criteria demonstrated (AC-1,2,3,4,8,9). AC-5,6,7,10 verified by automated tests."

## Definition of Done

- [ ] Design section complete (current state, ADRs, relevant diagrams)
- [ ] All acceptance criteria met
- [ ] All tests pass (red→green verified)
- [ ] Automated test script passes
- [ ] Demo recording captured (User Journey, not test output)
- [ ] Structural review passed (file sizes, SRP, ARCHITECTURE.md)
- [ ] Documentation updated per plan
- [ ] No regressions (full test suite green)
- [ ] Two-stage review passed (spec compliance + code quality)
- [ ] Feature brief generated in docs/briefs/
- [ ] Comprehension interview passed
- [ ] ADR recorded and /memorized
- [ ] Retro completed

## Spec Validation Checklist

1. [x] User story is specific — role, capability, and benefit are concrete
2. [x] Current State describes what exists today
3. [x] Every design choice has an inline ADR with at least one alternative
4. [x] Relevant ASCII diagrams included (state machine, profile interface, message format)
5. [x] Scope defines what's in — anything unlisted is out
6. [x] Every acceptance criterion has a test with Given/When/Then/Proves
7. [x] User Journey is concrete enough to serve as a demo recording script
8. [x] Approach constraints are positive and specific to this feature
9. [x] Dependencies identify all modified files and downstream impact
10. [x] Refactoring needs assessed — greenfield project, no existing files. New files designed with SRP: no single file expected to exceed 200 lines given task decomposition (messenger.go is split across messenger.go, typing.go, verify.go)
11. [x] Documentation updates explicitly stated
12. [x] Tasks are self-contained enough for a fresh subagent to execute
13. [x] Automated test script is a concrete command that completes in <60s
14. [x] Demo recording shows the feature in use — not test output
15. [x] Definition of done has no subjective items

## ADR (completed post-implementation)

### Decision: Buffer verification needs retry logic
- **Context:** Initial implementation used a single capture-pane check 100ms after injection. Live testing showed the TUI hadn't rendered the text yet — verification failed even though injection succeeded.
- **Options considered:** (1) Longer single delay (simple but wastes time on fast renders), (2) Retry loop with backoff (handles variable render times), (3) No verification (faster but loses the safety check)
- **Chosen:** Retry loop — 5 attempts with 200ms intervals, check immediately on first attempt
- **Why:** Gives the TUI up to 1 second to render while still failing fast on actual injection failures. The first check is immediate (no sleep) to optimize the happy path.

### Decision: Remove TOCTOU ResolveTarget
- **Context:** The spec had a separate `ResolveTarget` step before `CapturePaneContent`. The efficiency review flagged this as a TOCTOU pattern — the pane could disappear between the two calls.
- **Options considered:** (1) Keep both calls (belt and suspenders), (2) Remove resolve, let capture-pane fail naturally
- **Chosen:** Remove resolve, keep only ValidateTarget for format checking. capture-pane produces a clear error if the target doesn't exist.
- **Why:** One fewer subprocess fork per send. Same error clarity. No TOCTOU window.

### Decision: sendContext struct for pipeline decomposition
- **Context:** The code quality review flagged `Send()` at 139 lines. The spec's coding principles required 5-15 line functions.
- **Options considered:** (1) Free functions with many parameters, (2) Method receiver on a context struct, (3) Channel-based pipeline
- **Chosen:** sendContext struct with methods. Each pipeline step is a method that reads/writes shared state.
- **Why:** Clean decomposition without parameter sprawl. Each method is 5-15 lines. The struct holds the natural shared state (target, profile, capture function, result).

## Retro (completed post-implementation)

- **Went well:** Parallel agent execution was effective — launched 3-4 agents simultaneously for independent tasks (format, typing, verify, list). All produced working code that compiled together on first integration. The spec's dependency graph made parallelism safe.
- **Went well:** The capture-pane exploration during Task 1 (capturing live CC panes) gave us exact patterns that directly became test fixtures. Real data beats guessing.
- **Didn't go well:** The sonnet agent for message formatting was slower than expected (52s) while the opus agents ran in ~80s with much more complex tasks. Budget was available for opus throughout — should have used opus from the start.
- **Didn't go well:** The initial buffer verification (100ms single check) failed on live testing. The spec didn't anticipate TUI render latency. This should have been caught by specifying a retry requirement in the AC, not discovered during integration.
- **Process change:** When specifying verification/polling ACs, always include retry behavior and timing expectations. "Verify X appears" should specify "within Y ms with Z retries" to prevent implementation ambiguity.
