# closure-1 — fix-approval-state-regex

**Closed:** 2026-08-04 · **Gear:** direct · **Cycle:** 1

## Outcome

Panes are no longer marked unreachable by approval-shaped conversation. The
approval-state check in the Claude Code profile scanned the whole capture with a
prose-shaped regex and no structural gate, so text like "Yes — … no …" on one
wrapped line classified a pane as holding an approval dialog — a terminal,
--force-proof refusal that kept one pane unreachable for six days. `DetectState`
now applies the dialog invariant once, for both dialog states: a dialog only
counts when the prompt area is absent, because a real dialog replaces it.

## What earned its way out of this cycle

- **The fix** — f8556c9: gate hoisted into `DetectState`
  (internal/profile/claudecode.go), twin predicates inlined, regexes no longer
  run per poll tick when the prompt box is visible. Regression fixture
  `approvalProsePane` derived from the live capture of the six-day pane.
- **errcheck zero** — 4ac6333: all 20 pre-existing unchecked-error lint findings
  annotated with the repo's `_ =` convention; `golangci-lint run` now reports 0.
- **Two filed MC ideas** (2026-08-04): fold approval detection into the single
  dialog path (label-only distinction for the sole consumer); state the
  errcheck-ignore policy once in .golangci.yml.
- **A grounded answer on session state**: `claude agents --json` (and the
  registry files it fronts, `~/.claude/sessions/<pid>.json`) reports
  `waiting`/`waitingFor: "permission prompt"` for interactive sessions —
  verified live. The scrape remains necessary only for registry-blind modals
  (rewind), which is the architecture agent-msg already has.

## What got deferred

- **Fog (owed):** the dialog-path consolidation — one detection path, approval
  as a label refinement, dead alternates ((y)/(n)) trimmed. MC idea filed;
  do before any consumer starts trusting the approval/modal distinction.
- **Out of scope (settled):** a .golangci.yml is a lint-policy decision for
  Jolley, not cleanup — MC idea filed; per-site markers stand until then.

## How the cycle went

Personal-direct worked as designed: zero stops before the work — issue found
(MC title only; the idea body never made it into the work item, so Orient
reconstructed the problem from the code and the event log), fix landed, first
user exchange was a mid-cycle side question. The event log paid for itself:
cycle 2's observability work is what turned "the regex is loose" into "this
exact pane, six days, wrap-dependent" in three greps. The /simplify fan-out
earned its keep — four agents converged on the same mechanism from different
angles, which is what made applying it obviously right. One workflow note: MC
drops the idea body before every phase prompt (known residual in
spiral-subsystems), which on a personal project leaves the working session
reconstructing the issue; passing the body through for personal projects would
have saved the hunt.
