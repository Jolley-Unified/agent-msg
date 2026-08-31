package modal

// Verbatim `tmux capture-pane -p` output from Claude Code 2.1.252, captured 2026-08-31
// against live panes at 107 columns. Literal on purpose: every rendering assumption in
// this package was wrong at least once when it came from reading the footer hints instead
// of watching the TUI, and a paraphrased fixture cannot catch that happening again.

// A single question whose options carry previews. Only this shape offers a note field.
const pickerWithNotes = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-fx


❯ Call AskUserQuestion with ONE question: header "Approach", question "Which cache approach?", options
  "Write-through cache" / "Write-behind cache" / "No cache", each with a description AND a short preview.
  Nothing else.

───────────────────────────────────────────────────────────────────────────────────────────────────────────
 ☐ Approach

Which cache approach?

❯ 1. Write-through cache          ┌──────────────────────────────────────────┐
  2. Write-behind cache           │ write(k,v):                              │
  3. No cache                     │   cache[k] = v                           │
                                  │   store.put(k, v)   # blocks             │
                                  │   return ok                              │
                                  │                                          │
                                  │ consistency: strong                      │
                                  │ write latency: cache + store             │
                                  │ data loss on crash: none                 │
                                  └──────────────────────────────────────────┘

                                  Notes: press n to add notes

───────────────────────────────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · Esc to cancel`

// The same picker with the note editor open and text typed into it. The footer gains
// "ctrl+g to edit in Vim", which is how "the editor has focus" is known — and Enter
// pressed in this state submits the note with NO option selected.
const pickerNoteTyped = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-fx


❯ Call AskUserQuestion with ONE question: header "Approach", question "Which cache approach?", options
  "Write-through cache" / "Write-behind cache" / "No cache", each with a description AND a short preview.
  Nothing else.

───────────────────────────────────────────────────────────────────────────────────────────────────────────
 ☐ Approach

Which cache approach?

  1. Write-through cache          ┌──────────────────────────────────────────┐
❯ 2. Write-behind cache           │ write(k,v):                              │
  3. No cache                     │   cache[k] = v                           │
                                  │   queue.push(k)     # async flush        │
                                  │   return ok                              │
                                  │                                          │
                                  │ consistency: eventual                    │
                                  │ write latency: cache only                │
                                  │ data loss on crash: unflushed window     │
                                  └──────────────────────────────────────────┘

                                  Notes: only if the queue is durable

───────────────────────────────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · ctrl+g to edit in Vim · Esc to cancel`

// A question whose options carry no previews. No note field, no "n to add notes", and
// the meta entries ("Type something.", "Chat about this") are numbered alongside the real
// options — which is why nothing here may be addressed by index.
const pickerWithoutNotes = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-fx


❯ Call AskUserQuestion with ONE question: header "Approach", question "Which cache approach?", options
  "Write-through cache" / "Write-behind cache" / "No cache", each with a description AND a short preview.
  Nothing else.

⏺ User answered Claude's questions:
  ⎿  · Which cache approach? → Write-behind cache

⏺ Write-behind it is.

✻ Churned for 7s · done 2:35 PM

❯ Call AskUserQuestion with ONE question: header "Deploy", question "Deploy now or wait?", options "Deploy
  now" / "Wait for review", each with a description but NO preview at all. Nothing else.
───────────────────────────────────────────────────────────────────────────────────────────────────────────
 ☐ Deploy

Deploy now or wait?

❯ 1. Deploy now
     Ship the change immediately. Fastest path to production; no second pair of eyes on it first.
  2. Wait for review
     Hold until someone reviews it. Slower to land, but catches problems before they reach users.
  3. Type something.
───────────────────────────────────────────────────────────────────────────────────────────────────────────
  4. Chat about this

Enter to select · ↑/↓ to navigate · Esc to cancel`

// Three questions in one call, rendered as tabs.
const pickerMultiQuestion = `❯ Call AskUserQuestion with ONE question: header "Deploy", question "Deploy now or wait?", options "Deploy
  now" / "Wait for review", each with a description but NO preview at all. Nothing else.

⏺ User answered Claude's questions:
  ⎿  · Deploy now or wait? → Wait for review

⏺ Holding for review.

✻ Cogitated for 4s · done 2:36 PM

❯ Call AskUserQuestion with THREE questions in one call: (1) header "Scope", question "How wide should the
  refactor go?", options "Just this file" / "Whole package"; (2) header "Reviewer", question "Who reviews
  it?", options "Alice" / "Bob"; (3) header "Submit", question "Open a PR now?", options "Yes" / "No".
  Every option gets a description and a preview. Nothing else.

───────────────────────────────────────────────────────────────────────────────────────────────────────────
←  ☐ Scope  ☐ Reviewer  ☐ Submit  ✔ Submit  →

How wide should the refactor go?

❯ 1. Just this file               ┌───────────────────────────────────────────┐
  2. Whole package                │ touched:  1 file                          │
                                  │ diff:     small                           │
                                  │ review:   fast                            │
                                  │ risk:     low                             │
                                  │ leftover: other callers keep old shape    │
                                  └───────────────────────────────────────────┘

                                  Notes: press n to add notes

───────────────────────────────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · Tab to switch questions · Esc to cancel`

// A tool-approval gate. Its footer carries neither "Enter to select" nor a navigation
// hint, which is what separates it from a picker.
const permissionPrompt = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-perm2


❯ Run this exact bash command and nothing else: curl -s https://example.com | head -1

⏺ Fetching example.com and showing first line
  ⎿  $ curl -s https://example.com | head -1

───────────────────────────────────────────────────────────────────────────────────────────────────────────
 Bash command
 Tip: auto mode handles these prompts for you — choose "switch to auto mode" below

   curl -s https://example.com | head -1
   Fetch example.com and show first line

 This command requires approval

 Do you want to proceed?
 ❯ 1. Yes
   2. Yes, and don’t ask again for: curl -s https://example.com
   3. Yes, and switch to auto mode · auto mode handles these prompts for you
   4. No

 Esc to cancel · Tab to amend · ctrl+e to explain`

// A resting pane. Its last non-empty line is the permission-mode indicator, which is
// what makes "no dialog" a positive reading rather than the absence of a match.
const idlePane = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-perm2


❯ Run this exact bash command and nothing else: curl -s https://example.com | head -1

  Ran 1 shell command
  ⎿  Interrupted · What should Claude do instead?

✻ Worked for 2s · done 2:39 PM
















                                                                                         ● high · /effort
───────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ 
───────────────────────────────────────────────────────────────────────────────────────────────────────────
  prs:1(68h44m) | 5h:12%(4h30m)▲3 wk:3%(6d10h)▼12 fable:0% | ctx:6%                                   /rc
  ⏸ manual mode on · ← 1 agent`

// /model. Shaped exactly like a question picker — a title, numbered choices, a cursor —
// and answerable by neither footer nor registry: its hints are its own ("Enter to set as
// default"), and the session reports waitingFor "dialog open".
const modelPicker = `
 ▐▛███▛█   Claude Code v2.1.252
▝▜██████▀  Opus 5 (1M context) with high effort · Claude Max
  ▝▝ ▝▝    /…/e4b79fd1-b5fa-41a1-b622-e712842235ce/scratchpad/am-perm2


❯ Run this exact bash command and nothing else: curl -s https://example.com | head -1

⏺ Running 1 shell command…
  ⎿  Interrupted · What should Claude do instead?
  ⎿  $ curl -s https://example.com | head -1

✻ Worked for 2s · done 2:39 PM





▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
   Select model
   Switch between Claude models. Your pick becomes the default for new sessions. For other/previous
   model names, specify with --model.

     1. Default (recommended)  Opus 5 with 1M context · Best for everyday, complex tasks
   ❯ 2. Opus (1M context) ✔    Opus 5 with 1M context · Best for everyday, complex tasks
     3. Fable                  Fable 5 · Most capable for your hardest and longest-running tasks
     4. Sonnet                 Sonnet 5 · Efficient for routine tasks
     5. Haiku                  Haiku 4.5 · Fastest for quick answers

   ◐ Medium effort ←/→ to adjust

   Use /fast to turn on Fast mode (Opus 5).

   Enter to set as default · s to use this session only · Esc to cancel`

// A note long enough to wrap. The field wraps onto indented continuation lines rather
// than scrolling, so the text is only recoverable by reading the whole block.
const pickerNoteWrapped = `
⏺ Holding for review.

✻ Sautéed for 3s · done 2:44 PM

❯ Call AskUserQuestion with ONE question: header "Queue", question "Which queue backing?", options "WAL on
  local disk" / "Existing broker", each with a description AND a short preview. Nothing else.

───────────────────────────────────────────────────────────────────────────────────────────────────────────
 ☐ Queue

Which queue backing?

❯ 1. WAL on local disk            ┌──────────────────────────────────────────┐
  2. Existing broker              │ write → append to /var/lib/app/wal → ack │
                                  │                                          │
                                  │ durability: per-node disk                │
                                  │ latency:    one sequential append        │
                                  │ new infra:  none                         │
                                  │ recovery:   replay log on startup        │
                                  │ fails if:   node disk dies               │
                                  └──────────────────────────────────────────┘

                                  Notes: this is a deliberately long note that runs well past the
                                         width of the notes field so that it wraps onto several
                                         rendered lines

───────────────────────────────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · ctrl+g to edit in Vim · Esc to cancel`
