# act-1 — fix-approval-state-regex

**Cycle:** 1 · **Gear:** direct · 2026-08-04

## What was done

Fixed the approval-state false positive in Claude Code pane detection. `DetectState`
now applies one structural gate to both dialog states: `StateApproval` and
`StateModal` can only be detected when the prompt area is absent, because a real
dialog replaces it. The gate lives once in `DetectState` (internal/profile/claudecode.go),
where `promptArea` is computed; the former `isApprovalState`/`isModalState` helpers —
which the cleanup review found had converged to structurally identical one-liners —
were inlined. The cheap `promptArea == ""` check now also short-circuits both
whole-capture regex scans in the common prompt-visible case (per-poll-tick hot path).

Root cause (from orient-1.md): the approval check scanned the entire capture with a
prose-shaped regex and no structural gate, so conversation text ("Yes — … no …" on
one wrapped line) classified panes as holding an approval dialog; the messenger's
refusal for that state is terminal and ignores --force, so one pane was unreachable
for six days (eventlog, 2026-07-30 → 2026-08-04).

Also: fixed all 20 golangci-lint errcheck findings repo-wide (explicit `_ =` /
`_, _ =` on best-effort writes and closes, following existing repo convention) —
the no-pre-existing-excuses rule; none were in the bug-fix path.

## Artifacts

- Working tree on branch `spec/2026-08-04-fix-approval-state-regex` (uncommitted —
  commit happens at Close per spiral convention).
- Core fix: `internal/profile/claudecode.go` (gate hoisted into `DetectState`,
  helpers inlined, rationale comment carries the six-day incident).
- Regression test: `internal/profile/claudecode_test.go` — `approvalProsePane`
  fixture (derived from the live capture of the six-day pane) + `TestDetectState`
  row expecting `StateIdle`.
- errcheck sweep: cmd/ctx.go, cmd/detach.go, cmd/list.go, internal/eventlog/
  eventlog.go + _test.go, internal/flock/flock.go.

## End-state status

- **Approval-shaped prose no longer classifies as approval** — MET. Test-first: the
  new fixture failed red on the unfixed code (`DetectState = approval, want idle`),
  green after the gate. That red run is also the mutation proof the test pins the fix.
- **Real approval dialogs still refuse** — MET. `TestDetectState/approval` and
  `TestStatesRefusingInput` (approval, picker, rewind, processing) green against the
  verbatim `approvalPane` fixture.
- **Full gates** — MET. `go test ./...` all packages ok; `make test` exit 0 with
  31/31 hook-harness checks and statusline tests; gofmt/vet clean;
  `golangci-lint run` 0 issues (was 20).

## Review finding dispositions

/simplify ran as four parallel agents (reuse / simplification / efficiency / altitude):

- **Duplicated gate across two identical predicates** (3 agents converged) — **fixed
  now**: gate hoisted into `DetectState`, helpers inlined.
- **Regex scanned before the cheap gate on the poll-tick hot path** — **fixed now**:
  same hoist; regexes only run when `promptArea == ""`.
- **Loose approval regex barely earns its keep; approval/modal distinction is
  label-only for the sole consumer** — **follow-up created**: MC idea "Fold approval
  detection into the single dialog path" (agent-msg, 2026-08-04 17:09Z).
- **Per-site `_ =` markers instead of a stated .golangci.yml policy** — **follow-up
  created**: MC idea "State the errcheck-ignore policy once in .golangci.yml"
  (agent-msg, 2026-08-04 17:09Z) — lint policy is Jolley's call.

## Proof of work

Command-observable, before/after on the same fixture:
- Before (unfixed code): `--- FAIL: TestDetectState/approval-shaped_prose,_prompt_on_screen`
  — `DetectState = approval, want idle`.
- After: full suite green, `make test` exit 0.
Live corroboration during Orient: the six-day-refused pane captured mid-turn with a
normal prompt box and no dialog; a Go probe showed the `\byes\b.*\bno\b` alternate
matching its prose in one capture and not matching minutes later after re-wrap —
the intermittence the eventlog shows.

## Failures worth remembering

None — no failed approaches this cycle.

## Surfaced for a sibling spiral or future cycle

- The two MC ideas above.
- Observation (from the mid-cycle question): Claude Code's native session registry
  (`~/.claude/sessions/<pid>.json`) reports `waiting`/`waitingFor: "permission
  prompt"` for real approvals — the scrape's approval signal is redundant with the
  registry except where the registry is absent/stale or the modal is registry-blind
  (rewind). Relevant input to the fold-dialog-path idea.
