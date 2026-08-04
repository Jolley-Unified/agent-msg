# Subsystems to orient on

**Cycle:** 1 · **Written by:** /spiral-subsystems (throwaway session)

> Blind block off — personal project. The working session reads the issue
> directly; these areas are a head start, not a restriction.

## Areas

### 1. Agent-state detection profiles — how a tmux pane capture is classified into an agent's current state (idle, busy, prompt-owning dialogs, etc.) per agent type.
- **Boundary:** `internal/profile/` — the per-agent profiles (Claude Code, Codex), the shared state model, and the registry.

### 2. Delivery gating — the decision and delivery machinery that consumes detected state to decide whether and when it's safe to act on a pane.
- **Boundary:** `internal/guard/` and `internal/messenger/` — the guard's decision logic and the typing/verify/outcome flow.

## Confidence

High on area 1, medium on area 2 (it's the consumer of area 1's output); next most likely: the event log path (`internal/eventlog/` and its `cmd` entry point).
