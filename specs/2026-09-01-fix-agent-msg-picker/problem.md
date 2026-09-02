# Problem: fix-agent-msg-picker

**Status:** defining
**Created:** 2026-09-01
**MC Item:** mc-fix-agent-msg-picker / phase 01-define-107402

## User Story

As Jolley relaying a decision from the CoS pane, I want `agent-msg answer` to deliver into
the AskUserQuestion pickers Claude Code actually renders — not the one modal-relay
imagined — so that a relayed answer lands instead of refusing.

## Context

### What shipped, and what it scored

`agent-msg answer` merged 2026-09-01 14:26 (`bddd56e`, pipeline modal-relay). Its harness
reported 12/12. In its first hour live it delivered once and refused three times, every
attempt from the CoS pane:

| # | Time | Target | Outcome |
|---|---|---|---|
| 1 | 15:14 | `mc-encounter-code-fee-upload:0.0` | delivered, option + note |
| 2 | 15:21 | `mc-cos-protocol-v1:0.0` | refused: "showing a none dialog" |
| 3 | 15:32 | `mc-rename-slug:0.0` | refused: "no option on screen matches" |
| 4 | 15:32 | `mc-rename-slug:0.0` | aborted twice: "picker changed between reads" |

All four are recorded verbatim in `~/.claude/.ctx/events.jsonl`. The eventlog stores the
refusal reason but not the frame that produced it, so specimen 2's pane is unrecoverable —
that pane has since closed. Specimens 3 and 4 were captured live at 15:34 with
`tmux capture-pane -e` into `specimens/mc-rename-slug_0_0.esc`, minutes before that picker
also closed. That capture is the primary evidence for this work.

### Why the harness said 12/12

Not because the fixtures were invented. `fixtures_test.go:3` records them as verbatim
`capture-pane -p` output from live panes, and they are.

The gap is narrower and harder to see. Every one of them was captured off panes that
`scripts/live-harness.sh` drove, and that script asks for exactly one picker shape
(`live-harness.sh:217`): one question, two short options, previews on. Short labels on a
107-column pane never wrap. A single question never renders a tab bar. A pane nobody has
queued a message into never renders a composer below the footer.

So the fixtures are real frames of a real picker — and they are all the *same* picker. The
suite was green, honest, and blind to every shape it had never been pointed at. Widening
the shapes the harness renders is therefore part of the fix, not a test-hygiene afterthought:
`scripts/picker-variants.sh` exists to make the harness produce the frames that break it.

### The specimen

`specimens/mc-rename-slug_0_0.txt`, captured 15:34, lines 20–40:

```
 20|❯ 1. Leave a symlink at the       ┌────────────────────────────────────────────────┐|
 21|    old path                      │ specs/2026-09-01-rename-slug -> …-slug-rename   │|
 22|  2. Message the pane             │ specs/2026-09-01-slug-rename/   (real dir)      │|
 23|  3. Both                         │                                                │|
 24|  4. Nothing — accept it          │ Agent writes problem.md to the OLD path         │|
 …
 33|                                  Notes: press n to add notes|
 35|────────────────────────────────────────────────────────────────────────────────────|
 36|  Chat about this|
 38|Enter to select · ↑/↓ to navigate · n to add notes · Tab to switch questions · Esc to cancel
 40|  › Message from @agent-msg: [cos:0.0 -> mc-rename-slug:0.0] [RELAY:JOLLEY …
```

Three defects in one frame.

### Root cause A — the footer is not the last non-empty line

`modal.Classify` reads the dialog footer as `lastNonEmpty(capture)`. Here that returns line
40, the composer holding a queued message, not line 38. Nothing matches, so the frame
classifies as `DialogNone` and `answer` refuses.

The package doc states the premise this rests on:

> Classification here anchors on the dialog's own footer — the last non-empty line of the
> frame, which a dialog owns and scrollback cannot reach.

The capture falsifies it. Claude Code renders the input composer *below* the dialog footer.
The line that broke it is agent-msg's own queued `send` output.

Specimen 2 is the same defect. Its footer was
`Enter to select · ↑/↓ to navigate · n to add notes · ctrl+g to edit in Vim · Esc to cancel`,
which `Classify` would have accepted; the pane also showed `Jump to bottom (click) ↓` below
it. `noteEditorFooter` (`ctrl\+g to edit in vim`) already exists and already works. The
dispatch's requirement (a) — "recognise the note-entry variant and the ctrl+g footer" — is
misdiagnosed. There is one bug here, not two.

### Root cause B — wrapped labels, truncated at a moving wrap point

`parseOption` reads one rendered line. Line 20 yields `Leave a symlink at the`; line 21's
`old path` is dropped. Specimen 3's refusal shows the whole option set truncated this way:

```
no option on screen matches "Always allow, migrate everything".
On screen: Allow unless a phase is | Refuse while any session | Always allow, migrate
```

The wrap point is not fixed. The option column's width is set by the preview panel drawn
beside it, and each option has its own preview. Moving the cursor swaps the panel, changes
the column width, and re-wraps every label — so the truncated first lines change while the
picker's content does not.

That is also specimen 4. `Question.Fingerprint` already hashes the question and option set
rather than the raw capture, so the dispatch's requirement (c) describes a fix that is
already in place. What changed between reads was the *parse*, not the picker:
`focusTarget` pressed ↓, the column reflowed, and the labels in the hash changed.

This unification is **inferred, not observed** — the pane closed before it could be
re-driven. The evidence is the abort latencies, 1327ms and 3700ms, both well past the point
where keys had been sent, which places the abort inside `focusTarget` rather than at the
opening `confirmUnchanged`. The direction of the reflow does not matter: whether a wider
column unwraps a label or a narrower one re-wraps it, a one-line read changes and the fix
is the same. AC-3, driven live under AC-12, is what confirms it.

### Root cause C — the statusline anchor requires a parenthetical

`profile.usageStatsPattern` is `\d+h:\d+%\(`, requiring the parenthetical. The statusline
does not always render one. From `~/.claude/scripts/statusline.sh:482-486`:

```bash
if [[ -n "$five_hr_reset_str" ]]; then
    five_hr_part="5h:${five_hr_color}${FIVE_HR}%${RESET}${DIM}(${five_hr_reset_str})${RESET}${five_hr_pace}"
else
    five_hr_part="5h:${five_hr_color}${FIVE_HR}%${RESET}${five_hr_pace}"
fi
```

`format_reset_time` returns empty whenever `resets_at` is absent or unparseable, and the
else branch then emits `5h:63%▼11` — percentage, pace marker, no parenthetical. So the
post-reset form is *derived from source*, not guessed: no parenthetical and no space.

When that form renders, `findStatsLine` returns -1, `extractPromptArea` returns empty, and
`DetectState` falls through to scanning the whole capture with `approvalPattern` — the exact
false-approval class that `spec/2026-08-04-fix-approval-state-regex` was opened to fix. This
is what put `PANE=approval` in specimen 3's `agent-msg list` output.

It is unfixed on every branch in this repo. Only `gemini/agy-support` carries a variant,
`\d+h:\s*\d+%`, whose `\s*` this statusline never emits. There is no `pinned-cos-fleet`
branch here, so it is this pipeline's to fix.

The dispatch's requirement (d) — "PANE=approval vs modal must not gate answer" — is already
true. `cmd/answer.go` calls `resolveTarget` (`cmd/send.go:156`) and `answerer.Answer`, and
neither reaches `internal/profile`; `internal/answerer` and `internal/modal` do not import
it either. Verified by reading the call path, not by grepping for the import — `answer.go`
shares package `cmd` with `list.go`, so an import would not have to appear in it. The pane
state never gated `answer`. It is a `list` display defect.

### What the tab bar actually means

Undocumented anywhere, and read off a live pane rather than guessed:

```
←  ☒ Scope  ☐ Reviewer  ☐ Timing  ✔ Submit  →
     answered    open       open    the commit button
```

`☐` is a question not yet answered, `☒` one that has been, and the trailing `✔ Submit` is
the button — always present, always carrying its ✔, and not a question. The existing
`parseTabs` comment says an answered tab "renders under a second marker alongside its
unanswered form", which is wrong; the `☐ Submit  ✔ Submit` that produced that reading was a
question genuinely *named* Submit plus the button. Counting the button as a question makes
every such picker look permanently one answer short.

### The safety property this work must not spend

Root cause A is fixed by loosening the footer anchor, and that anchor is what keeps a
permission prompt unanswerable and keeps conversation prose from reading as a dialog. One
pane in this repo's history spent six days refusing every send as "approval prompt open"
over ordinary prose. A looser anchor that reintroduces either failure is a worse outcome
than the refusals being fixed here — a relayed answer to a permission gate is not
recoverable.

Proving that turned up a related documentation defect, which predates this work. `README.md`
and `cmd/answer.go` both said `send` "refuses every dialog". It no longer does, and has not
since the peer-socket transport landed: `trySendPeer` runs before `detectProfile`
(`messenger.go:141`), so the socket path never looks at the screen and never reaches the
dialog refusal. A `send` at an open gate exits 0 and queues.

That is not a hole — a queued message cannot answer a gate, only a keystroke can, and
neither path sends one — but it means the property is narrower than the sentence claimed.
Both documents now state the property that actually holds: `send` never *answers* a dialog,
by refusing on the tmux path and by pressing nothing on the peer path. `send` itself is
unchanged; only the description of it was wrong.

### Decisions taken during this phase

- Multi-question pickers are in scope: answer the tab that holds focus. The live specimen is
  one, so excluding them leaves the pane that prompted this work still unanswerable.
- A relay whose selection completes the last unanswered tab presses Submit (Jolley,
  2026-09-01). Flagged and accepted at the time; **later reversed by evidence** — the screen
  that follows the last question refuses on both signals independently, so implementing this
  would mean overriding both. See AC-6.
- A note field found already open is cleared, and this relay's own note typed in its place
  (Jolley, 2026-09-01). Flagged and accepted: the cleared text may be words a human was
  mid-typing, so what was cleared is reported rather than discarded silently.
- The statusline regex is relaxed now, with a fixture for each form. The post-reset form was
  going to be reconstructed; reading `statusline.sh` made it derivable instead.
- Proof is fixtures plus a live run. Fixtures prove the parse, the live run proves the
  keystrokes. Modal-relay had only the first and scored 12/12.

### What each criterion rests on

`scripts/picker-variants.sh` closed most of this gap by rendering each shape against a real
session and saving the frame. What remains reconstructed is recorded rather than left to be
discovered.

| Evidence base | ACs |
|---|---|
| Captured live and exercised end to end by the sweep | 1, 2, 3, 5, 6, 7, 9, 10, 12 |
| Captured from the field — the 15:34 `mc-rename-slug:0.0` frame | 1, 2 |
| Derived from source — `statusline.sh:482-486` | 8 |
| Reconstructed — no capture of this state exists | 4, 11 |

AC-11 is a synthesised frame: conversation prose quoting a key hint, which nothing observed
has produced. AC-4's message wording is a design choice, not an observation.

Every claim of a fix here has two independent proofs: a unit test that fails against the
shipped parser and passes against the fixed one, and a live run that answers the shape on a
real pane.

`~/.pi/grounding/memory-brief.sh` timed out at its 20s retrieval cap, so no prior-knowledge
brief informed this phase.

## Acceptance Criteria

### AC-1: A picker with the composer rendered below its footer is classified as a question
- **Given:** the captured frame `specimens/mc-rename-slug_0_0.esc`, whose picker footer is
  line 38 and whose last non-empty line is line 40, a composer holding a queued message
- **When:** `modal.Classify` reads it
- **Then:** it returns `DialogQuestion`, and `modal.Parse` reads the picker below line 38

### AC-2: A wrapped option label matches against its full text
- **Given:** the same frame, whose first option renders as `1. Leave a symlink at the`
  on line 20 and `old path` on line 21
- **When:** `Question.Match` is asked for `Leave a symlink at the old path`
- **Then:** it resolves to option 1, and `Question.Labels()` reports the joined text rather
  than the first line alone

### AC-3: Moving the cursor does not trip the changed-between-reads check
- **Given:** two frames of one picker taken during the AC-12 live run, before and after a ↓
  press, differing only in which option holds the cursor and therefore in where each label
  wraps — captured during that run, since no such pair exists today and hand-writing one
  would violate AC-9
- **When:** `Question.Fingerprint` is computed for both
- **Then:** the two fingerprints are equal, and the pair is kept as a fixture

### AC-4: A changed-between-reads refusal names which field differed
- **Given:** two captures of a picker whose question or option set genuinely changed
- **When:** the abort is raised
- **Then:** the message names the field that differed and shows both values, rather than
  reporting only the new prompt

### AC-5: The focused tab of a multi-question picker is answerable
- **Given:** the captured frame, a multi-question picker whose tab bar reads
  `←  ☐ Mid-phase  ☐ Branch  ✔ Submit  →` with focus on `Mid-phase`
- **When:** `answer` is asked for an option belonging to the focused tab
- **Then:** it selects that option, having pressed Tab at no point, and confirms delivery
  from the tab bar — `Mid-phase` now shows `✔` and focus has moved on — rather than from the
  transcript, which shows nothing until Submit is pressed
- **And:** with tabs still unanswered, the picker is left open for a human or a further
  relay, and `answer` reports this as delivered rather than as an incomplete answer

`confirmLanded` today waits for the picker to close and for the transcript to name the
option. On a multi-question picker neither happens until Submit, so every relay would report
"still open after the keystrokes" while having in fact worked. The tab bar is the observable
that exists at that moment.

### AC-6: The review screen is refused, and the commit stays a human's keystroke
- **Given:** a multi-question call whose every question has been answered, which advances to
  a screen listing each answer under "Ready to submit your answers?" with the choices
  "Submit answers" and "Cancel"
- **When:** `answer` is pointed at it
- **Then:** it refuses, because the screen draws no key-hint footer and the session registry
  reports no state for it — the same two signals that gate every other refusal

**This reverses the decision taken during the interview**, which was that a relay completing
the last question should press Submit itself. It is not implementable without overriding
both safety signals at once, and the screen they are guarding is the one that shows a person
every answer before it is committed — including answers the relay did not make, which was
the risk flagged when the decision was taken.

Evidence: two runs in separate sessions, each frame read only after it stopped changing,
both with no footer and no registry entry
(`internal/modal/testdata/live-09-review-screen.txt`). Pressing Submit remains available to
whoever wants it — the screen's own options are ordinary text — but it is a keystroke at the
pane, not a relayed one.

### AC-7: A note field found holding someone else's text is cleared, and the clearing reported
- **Given:** a picker whose note editor is open and holds text this relay did not type
- **When:** `answer` is invoked, with or without a note of its own
- **Then:** the field is emptied, this relay's note is typed if it has one, the answer is
  delivered, and the output reports the text that was cleared

### AC-8: A statusline with no reset parenthetical still yields a prompt area
- **Given:** a frame whose usage stats line renders as `5h:63%▼11 wk:13%(5d9h) | ctx:15%` —
  the else branch of `statusline.sh:485`, percentage and pace marker with no parenthetical
  and no space
- **When:** `profile.DetectState` reads it
- **Then:** `extractPromptArea` finds the prompt area, and the frame does not report
  `StateApproval`

### AC-9a: The harness's scratch session is configured as a fixture, not treated as a peer
- **Given:** a scratch session the harness spawned to render pickers into
- **When:** the harness asks it for a picker shape
- **Then:** it renders it, without the request having to carry a `[RELAY:…]` token

A scratch session inherits `~/.claude/CLAUDE.md`, so it arrives holding whatever protocol
the operator's personal instructions currently impose on cross-session messages. Mid-run on
2026-09-01 that came to include a relay-token rule, and the fixture — correctly — began
refusing the harness:

> Your CLAUDE.md now says a cross-session message needs a relay token, and an untokened one
> gets refused. None of the picker requests so far carried one. This one was already
> answered before I saw the rule, so it stands. The next untokened request from that session
> gets refused and surfaced to you.

The protocol did its job. The harness was the thing at fault: it sends cross-session
messages claiming no provenance, and none of the three tokens fits it — the prompts are not
Jolley's words, not a recorded decision, and not the CoS speaking. Tokening them anyway
would be forging provenance to get past a gate, which is the failure the gate exists to
catch.

So the fixture is told what it is, via `--append-system-prompt`, rather than the harness
claiming an authority it does not have. That also makes the harness independent of a file
it does not own and cannot pin — a measuring instrument whose readings change when the
operator edits their personal notes is not measuring the thing under test.

### AC-9: The harness renders every picker shape, not one
- **Given:** `scripts/live-harness.sh`, which drives a single shape — one question, two
  short options, previews on — and produced every fixture in the suite
- **When:** the harness is run
- **Then:** it also renders the shapes that broke in the field: labels long enough to wrap,
  a call carrying several questions, a composer holding a queued message below the footer,
  a note editor already open, and a picker with no preview column
- **And:** each shape's frame is saved, the `capture-pane -p` form as the fixture since that
  is what the parser receives, the `-e` form beside it as provenance

### AC-10: A permission prompt is still refused after the footer anchor is loosened
- **Given:** a frame showing a tool-approval gate, including one where a composer renders
  below the gate's footer
- **When:** `modal.Classify` reads it
- **Then:** it returns `DialogPermission`, and both `answer` and `send` refuse without
  pressing a key
- **And:** a key-hint line further above the frame's last line than a composer could push it
  is not read as this frame's footer, so the upward search cannot reach the conversation

The check that guards this must produce a real gate to check. Claude Code now defaults to
auto mode, which approves a harmless command on its own — the first version of this check
watched its session run the command unprompted and reported nothing wrong, which is worse
than no check because it reads as a pass. The gate session therefore runs
`--permission-mode manual`.

It must also assert the right thing, and two attempts at that were wrong before one worked:

| Assertion | Why it fails |
|---|---|
| the output contains "refuse" | The gate's message says it "is never answerable here" and never uses the word — so this fails exactly when the refusal works. It accused both verbs of answering a gate neither had touched. |
| the pane is byte-identical afterwards | A Claude Code pane repaints on its own — tips, timers, the working indicator. "The capture differs" is not evidence a key was pressed, and this failed at random. |
| **the dialog is still on screen** | What a keystroke would actually do here is answer the dialog and close it. Its still being up is the observation that carries the property. |

`send` is asserted separately and is allowed to exit 0: over the peer socket it queues
without pressing anything. Its tmux path — the one `prefix+e` forces, since `/exit` is a
slash command and never goes over the socket — must still refuse outright.

### AC-11: Conversation prose shaped like a picker still does not classify as one
- **Given:** a frame with no dialog open whose transcript contains picker-shaped text —
  numbered lines, `Enter to select`, an approval-shaped sentence
- **When:** `modal.Classify` and `profile.DetectState` read it
- **Then:** neither reports a dialog

### AC-12: The fix is proven against a live session, not only fixtures
- **Given:** `scripts/picker-variants.sh` driving a real Claude Code session through every
  picker shape
- **When:** it is run against the tree that ships
- **Then:** it passes, and its summary line is quotable as evidence

Met, 2026-09-01: **11 passed, 0 failed**, session `am-variants-60644` at 200x50.

| Variant | Result |
|---|---|
| 1 short labels, previews | answered `Banana`, note delivered |
| 2 no preview column | answered `Wait for review` |
| 3 wrapped labels | answered `Always allow the rename and migrate everything downstream` |
| 4 several questions, tabs | answered `Whole package`; bar became `☒ Scope ☐ Reviewer ☐ Timing` |
| 5 composer below the footer | footer on line 48, last non-empty line 50; answered `Write-behind` |
| 6 note editor already open | answered `Existing broker`, cleared and reported the text found |
| 7 every question in sequence | both answered; review screen refused |
| 8 permission gate | `answer` refused; `send --transport tmux` refused; `send` over the socket left the gate open |
