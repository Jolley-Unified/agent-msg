# agent-msg

Send messages between AI agent TUIs (Claude Code, Codex, Gemini, etc.) running in tmux panes.

## Install

```bash
go build -o agent-msg .
cp agent-msg ~/go/bin/  # or wherever your PATH points
```

Or:
```bash
make install
```

## Usage

### Send a message

```bash
# Send to a specific pane
agent-msg send -t memory:0.0 "what's your status?"

# Request a response
agent-msg send -t memory:0.0 -r "please share your findings"

# Dry run (show what would happen)
agent-msg send -t memory:0.0 --dry-run "test"

# With verbose output
agent-msg send -t memory:0.0 -v "debug this"

# Custom timeout (default 30s)
agent-msg send -t memory:0.0 --timeout 60 "long operation"

# Target this pane — for an agent messaging itself, or a hook messaging its own session
agent-msg send --self "note to self"

# Target by Claude Code pid, e.g. one read out of ~/.claude/sessions
agent-msg send --pid 73611 "hello"

# Skip waiting for a busy target (tmux path only; dialogs are still refused there)
agent-msg send -t memory:0.0 --force "this is urgent"

# Send with no routing header — required for slash commands
agent-msg send -t memory:0.0 --raw "/compact"

# Pin the delivery path (default: auto)
agent-msg send -t memory:0.0 --transport tmux "type this at the pane"
```

## Delivery paths

`--transport auto` (the default) prefers the socket and falls back to keystrokes.

**peer** — the target's Claude Code messaging socket, published as `messagingSocketPath`
in its registry entry. The message is queued into the session's own input queue, so
nothing waits on the target's state, nothing is typed at the pane, and text the target
has half-typed is left untouched. Output says `queued`, not `delivered`: the socket
confirms the listener took the frame, not that the message left an input buffer.

**tmux** — keystrokes typed into the pane, for everything the socket cannot carry:
a non-Claude TUI, a session speaking a peer protocol this binary does not write, and
slash commands, which only the pane's input layer intercepts. This path waits for the
target to be ready and refuses a target showing a dialog, even under `--force`, because
typed text would be consumed as the answer.

That refusal is a property of typing rather than a policy, so it does not carry over:
the peer path delivers to a session sitting on a dialog, because a queued message
cannot answer one.

Sends on the tmux path are serialized per pane — a second sender waits rather than
interleaving, since injecting is a read-modify-write on a shared prompt buffer. Peer
sends take no lock; a queue has no such buffer to race for.

### Slash commands need `--raw`

Claude Code only intercepts a line that *begins* with `/`. The normal routing header
(`[source -> target] `) pushes the slash off the start of the line, so the command arrives
as ordinary message text and does nothing. `--raw` drops the header.

### Answer a question modal

```bash
# Select an option in the AskUserQuestion picker a session is waiting on
agent-msg answer -t memory:0.0 "Write-behind cache"

# Select it and attach a note — delivered together, or not at all
agent-msg answer -t memory:0.0 "Write-behind cache" --note "only if the queue is durable"

# Show what would be answered, press nothing
agent-msg answer -t memory:0.0 "Write-behind cache" --dry-run
```

The option is matched by text against what is on screen, never by index, and the label that
actually matched is printed back. An index means nothing once the list re-renders or the
modal advances to its next question, and the two layouts Claude Code uses do not even
number their entries the same way.

**The note is part of the answer.** Decisions are steered by the note far more often than
by the bare choice — an option picked *with* a note that redefines it is a different
decision from the same option alone. So if a note was given and cannot be delivered, the
whole relay aborts with nothing selected and a non-zero exit. There is no fall back to
sending the selection on its own.

`answer` acts on one dialog and refuses every other:

| On screen | |
|---|---|
| `AskUserQuestion` picker, one question | answered |
| `AskUserQuestion` picker, several questions | answered one question at a time — whichever has focus. Tab is never pressed |
| The review screen that follows the last question | **refused** — it draws no footer and has no registry state, so the commit is a keystroke at the pane |
| Permission prompt / approval gate | **refused** — the gate exists because the action behind it is hard to undo |
| Anything not positively identified as a picker | **refused** |

Two independent signals have to agree before anything is pressed: the session registry's
own `waitingFor` (`input needed` for a picker, `permission prompt` for a gate, `dialog
open` for `/model`), and the dialog's footer. The rewind menu fails both — it reports
`idle` and its footer is its own. Every refusal names the rule that fired and what would
make it succeed.

`send` is unchanged and never answers a dialog, this one included. That separation is the
safety property, not tidiness: `~/bin/tmux-claude-restart.sh` (tmux `prefix+e`) sends
`/exit` to cancel a pane, and typing that into an open dialog does not cancel it — it
answers it, picking whatever the keystrokes land on.

How `send` holds that line depends on its transport, and the two differ. On the tmux path
it detects the dialog and refuses. On the peer socket it queues the message without
pressing anything — `trySendPeer` runs before TUI detection, so it never looks at the
screen and never reaches that refusal. A queued message cannot answer a gate; only a
keystroke can. So a `send` at an open dialog may well exit 0 while the dialog stays up,
untouched, and that is correct rather than a hole. What must never happen is a keystroke,
and neither path sends one.

### List targets

```bash
# Show all tmux panes and standalone peer-capable sessions (such as Claude Desktop)
agent-msg list

# Show only valid reachable agent targets (omits unknown shells)
agent-msg list --valid

# Machine-readable JSON output
agent-msg list --valid --json
```

When a target passed to `-t` does not exist, `agent-msg` searches all valid targets and
prints close matches ("Did you mean: ...") ranked by substring, token overlap, and edit
distance. Standalone Claude Desktop GUI sessions can be addressed by `pid:<N>`, `--pid`,
`--session-id`, or their live session name (for example `-t "Orchestration"`).

## Message Format

Messages are injected with a header showing source and target:

```
[agent-msg:0.0 -> memory:0.0] what's your status?
```

With `--respond`:
```
[agent-msg:0.0 -> memory:0.0] what's your status?

(agent-msg:0.0 has requested a response. Respond with:
`agent-msg -t agent-msg:0.0 <your response>`)
```

## How an answer is delivered

The keystroke sequence is ordered so the only irreversible press is the last one:

```
↑/↓ …… onto the matched option   (one press at a time, re-reading between)
n  …… open the note field
…… type the note
Esc …… close the note field, keeping the note
Enter …… select
```

`Esc` is what makes it atomic, and it is not what the footer implies. **`Enter` pressed
while the note field still has focus submits the note with NO option selected** — the
receiving session records `→ (notes only)`. `Esc` there keeps the note and hands focus back
to the option list, where `Enter` selects. `Esc` at the option list is never sent: it
cancels the picker, which the session receives as an answer.

The frame is re-read before every press and again before the one that commits; a picker
whose question, options or note support changed is abandoned rather than answered. That
last read also checks *where the cursor is*, which none of the earlier ones do — the
fingerprint deliberately ignores cursor position, so a human pressing an arrow key at the
pane during the half-second before `Enter` is invisible to every other check.

After `Enter`, the pane is re-captured to confirm the picker closed *and* that the
transcript shows one **more** answer naming the option than it did beforehand. Counted
rather than tested for presence: ask the same question twice in one session and the first
answer is still in the visible scrollback, where a presence test reads it and confirms a
selection that never landed. "The keystrokes were sent" is not a result.

A note field is only offered when the tool call gave its options previews. On a picker
without one, `--note` refuses before pressing anything.

## How It Works

1. **Resolve target** — verify the tmux pane exists
2. **Detect TUI** — identify which agent TUI is running (Claude Code, Codex, etc.)
3. **Check state** — wait for the pane to be idle (not processing, not in approval)
4. **Detect typing** — if user is typing, wait for a 2-second lull
5. **Save prompt** — capture any existing text in the prompt buffer
6. **Clear + inject** — clear input, type the message
7. **Verify + submit** — confirm message is in buffer, then press Enter
8. **Restore** — re-type the saved prompt content

## TUI Profiles

agent-msg uses a profile system to support different TUI applications:

| Profile | Status | Detection |
|---------|--------|-----------|
| Claude Code | Full support | Bottom chrome (`5h:...`, `⏵`, or Claude modal footer), `❯` prompt |
| Antigravity CLI (`agy`) | Full support | Fenced `>` prompt box, agy dialog footers, column-0 spinner/tip, startup splash |
| Codex CLI | tmux | `›` composer and GPT status line. Waits during turns unless forced. Refuses a draft because a paste placeholder cannot restore its contents. |

### Adding a profile

Implement the `TUIProfile` interface in `internal/profile/`:

```go
type TUIProfile interface {
    Name() string
    Observe(captureOutput string) (Observation, bool)
    InputMode(text string) InputMode
    ClearInputKeys() []string
    SubmitKeys() []string
}
```

Register it in `internal/profile/registry.go`.

## How a target's state is decided

Only the tmux path asks. The peer path never reads the pane and never detects the TUI:
a queued message does not care what is on screen, which is the whole reason to prefer it.

Two sources, and both have to agree before anything is injected.

**The session registry** (`~/.claude/sessions/<pid>.json`) is what Claude Code publishes
about itself: `busy`, `idle`, or `waiting` with a `waitingFor` reason. It is authoritative
for whether a turn is in flight, and it has to be — a busy session frequently renders
exactly like a resting one, with no spinner and an empty prompt.

**The pane scrape** (`tmux capture-pane`) covers what the registry does not: modal dialogs,
the contents of the prompt buffer, and confirmation that a message was consumed. The rewind
menu is the case that makes this non-optional — the registry reports it as `idle`, and
injecting there picks a menu entry.

Panes are joined to sessions on `#{pane_pid}`, which is Claude Code's own pid when it is the
pane's process, walking down to child processes when it was started from a shell. The
reverse join, from a session to its pane, walks up from Claude Code to the shell that started
it, and stops at another Claude Code, whose children belong to no pane. Liveness
comes from the process table rather than file timestamps, matching how Claude Code reaps its
own stale entries. **A missing registry entry means unknown, never idle** — a session sitting
in a startup dialog has not written one yet.

## Automatic context handoff

An optional loop that lets a long-running session keep working past a full context window:
it notices the threshold, writes down what it knows, compacts, and resumes from its own note.

| Piece | Role |
|---|---|
| `statusline.sh` addition | Publishes context % to `~/.claude/.ctx/<pid>.json`. Claude Code pushes that number to the status line and nowhere else. |
| `hooks/ctx-guard.sh` (Stop) | Past the threshold, asks the agent to write a handoff and run `self-compact`. |
| `bin/self-compact` | Argless. Defers a `--raw` `/compact` until the current turn ends. |
| `hooks/post-compact-resume.sh` (PostCompact) | Hands the handoff back and restarts the work. `Stop` does not fire after a compaction, and a compacted session sits idle rather than resuming. Consumes each handoff once. |
| `agent-msg ctx resolve` | Answers "which sidecar is this session's?" for both hooks. |

**Which sidecar is mine?** is a real question, not a lookup. The file is named after the claude
pid, pids get recycled, and a resumed session leaves its old sidecar behind — around two thirds
of `~/.claude/.ctx` belongs to processes that have exited. So the session id Claude Code hands
the hook on stdin is the authority: a sidecar naming a different session is rejected rather than
read, and where several claim the session, the live and most recent one wins instead of whichever
the directory listed first. "Live" is not `kill -0` — macOS reissues pids within hours while
sidecars outlive their writers by days, so a stale file's pid comes back around and reads as
alive. It means the pid is running *and* Claude Code's session registry agrees that pid still
belongs to this session. The hooks record which file they used, how old it was, and whether its
process still exists, so a bad read is counted rather than silent.

A handoff is consumed exactly once, stamped by its own mtime under `handoffs/.consumed/`. Without
that, a later *manual* `/compact` re-injected a resume against a handoff that could be days old.

Configuration, via the environment of the `claude` process:

| Variable | Default | Meaning |
|---|---|---|
| `AGENT_MSG_CTX_THRESHOLD` | `33` | Context % that triggers a handoff. Set low to exercise the loop. |
| `AGENT_MSG_CTX_COOLDOWN` | `300` | Seconds before the same session can trigger again. |
| `AGENT_MSG_CTX_MAX_FIRES` | `3` | Give up after this many triggers that did not free space. |
| `AGENT_MSG_CTX_DISABLE` | `0` | `1` turns the loop off. |

Two things to know before turning it on:

- **Hook settings are live-loaded, not read once at session start.** *(This corrects the
  opposite claim, which was recorded here as established fact.)* Hooks written to `settings.json`
  at 10:53:46 on 2026-07-28 first fired 13 seconds later, in sessions that had been running for
  between 33 minutes and 18 hours, none of them restarted. **There is no "it only affects new
  work" window**: editing a hook script changes behaviour in every running session immediately,
  so rolling one out is a live change to the whole fleet and wants to be treated as one.
- **The resumed agent needs to be able to read its handoff without a prompt**, so run
  sessions that use this with `--dangerously-skip-permissions` (`clauded`). Otherwise the
  resume stalls on a permission dialog and waits for a human, which defeats the point.

## Testing

```bash
# Unit tests
go test ./... -v

# The hooks, hermetically: own HOME, own sidecar dir, sends recorded not injected
./scripts/hook-test.sh

# Full test suite (unit + integration)
./scripts/test.sh

# Drive a real Claude Code session end to end — costs tokens
./scripts/live-harness.sh [rounds]
```

The live harness is where the interesting failures show up. `setsid` missing on macOS, a
paste rendered inline instead of collapsed to a chip, two senders interleaving into one
prompt — all three passed the unit suite and all three broke real sends.
