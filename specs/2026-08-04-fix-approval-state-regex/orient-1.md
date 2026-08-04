# orient-1 — fix-approval-state-regex

**Cycle:** 1 · **Gear: DIRECT** · Personal project, no survey — this sweep is the cycle's only read of the area.

## The problem

`isApprovalState` (internal/profile/claudecode.go:180) classifies a pane as holding a
tool/plan approval dialog by running `approvalPattern` over the **entire capture** —
scrollback conversation included. The pattern is prose-shaped
(`(?i)allow\s+\w+|\(y\)|\(n\)|approve|\byes\b.*\bno\b|do you want to proceed`,
claudecode.go:29), so ordinary assistant text trips it. A false `StateApproval` is a
**terminal refusal** in the messenger (messenger.go:298 — refusals are "not something
to wait out"), and it is deliberately not bypassable: one logged refusal on 2026-08-03
carries `forced:true` and was refused anyway. A misclassified pane is therefore
unreachable by `agent-msg send`, full stop.

## What I found

- **Live incidents, one target, six days.** `~/.claude/.ctx/events.jsonl` holds 20
  approval-refusal events; 12+ are `mc-https-github-com-unifiedhealth:0.0`, spanning
  2026-07-30 → 2026-08-04, with `session_status` flipping between `busy` and `idle`
  across them. No real approval dialog survives six days of active turns — this is a
  standing false positive.
- **The matching text is conversation prose.** Captured the pane live (2026-08-04
  10:59): it was mid-turn (`✽ Crafting… (2m 2s…)`) with a normal ❯ prompt box and no
  dialog. Its transcript contains `⏺ Yes — the plist runs the Go daemon … the response
  has no Server header …` — `\byes\b.*\bno\b` matches whenever that wraps onto one
  line. A re-capture minutes later wrapped differently and did **not** match (verified
  with a Go probe running each alternate against the capture) — the false positive
  comes and goes with line-wrap luck, which is why the eventlog shows scattered
  refusals rather than a solid wall.
- **The sibling function already solved this class.** `isModalState`
  (claudecode.go:189) requires `extractPromptArea(captureOutput) == ""` precisely so
  "ordinary conversation text that happens to quote a hint" can't trip it. A real
  dialog **replaces** the prompt area — the verbatim `approvalPane` fixture
  (claudecode_test.go:77) has no separators and no stats line, so
  `extractPromptArea` returns `""` for it. `isApprovalState`'s own doc comment states
  the same fact ("an approval dialog replaces the prompt area entirely") but uses it
  to justify scanning everywhere instead of using it as the gate.
- **Order of checks:** `DetectState` (claudecode.go:82) tests approval first, so the
  false positive shadows every other state, including processing and idle.
- **Consumers:** exactly one outside the package — messenger.go:298 treats
  `StateApproval` and `StateModal` identically (refuse). `internal/guard` does not
  consume pane state. Codex profile is a stub (`DetectState` returns `StateUnknown`),
  so the defect lives only in the Claude Code profile — no class-wide instance.

## Root cause

Ordinary conversation text classifies as an approval dialog because the approval
check lacks the structural gate its sibling has: it never asks whether the prompt
area — which a real dialog replaces — is still present.

## Design constraints

- **Reuse** — `DetectState` already computes `promptArea := extractPromptArea(captureOutput)`
  at claudecode.go:83. Gate on that value; don't recompute, and don't invent a new
  structural signal. Mirror `isModalState`'s stated rationale (claudecode.go:186-189).
- **Altitude** — fix the shared mechanism (the gate in state detection), not the
  symptom (no per-target overrides, no --force bypass for approval — the terminal
  refusal is a deliberate safety property for *real* dialogs and must survive).
- **Blast radius** — `isApprovalState` is package-private with one caller
  (claudecode.go:85); `StateApproval` has one external consumer (messenger.go:298)
  whose behavior for real dialogs is unchanged. Nothing else moves.
- **Cost surface** — runs per poll tick in `waitForReady` (readyPollInterval); the
  gate reuses an already-computed value, so cost is unchanged or lower.
- **Safety direction** — with the gate, a real approval dialog (prompt area absent)
  still matches; any leftover looseness in the regex now only fires when no prompt
  box is on screen, where refusing is the safe default. Keep the pattern's recall;
  the structural gate is the fix, not a regex golf pass.

## What would a survey plausibly have caught that this sweep didn't?

Nothing I can name — the sweep read the whole profile package, its tests, and the
one consumer seam; the fix touches nothing outside that.

## Size and gear

1 source file + its test file, ~10 lines of code change plus fixtures/tests
(~30-40 lines). One viable approach — the same gate the sibling check already uses.
Nothing cross-cutting: no exported contract changes, single external consumer
unchanged. → **DIRECT**.

## Open decisions

None.
