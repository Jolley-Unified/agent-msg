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
```

### List panes

```bash
# Show all detected agent TUI panes
agent-msg list

# Include non-agent panes
agent-msg list -v
```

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
| Claude Code | Full support | Usage stats line, ❯ prompt, ⏵ permissions |
| Codex | Stub (detection only) | Not yet implemented |
| Gemini | Not yet | — |

### Adding a profile

Implement the `TUIProfile` interface in `internal/profile/`:

```go
type TUIProfile interface {
    Name() string
    DetectTUI(captureOutput string) bool
    DetectState(captureOutput string) State
    ParsePromptContent(captureOutput string) string
    ClearInputKeys() []string
    SubmitKeys() []string
}
```

Register it in `internal/profile/registry.go`.

## Testing

```bash
# Unit tests
go test ./... -v

# Full test suite (unit + integration)
./scripts/test.sh
```
