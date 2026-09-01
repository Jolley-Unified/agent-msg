package answerer

// Verbatim `tmux capture-pane -p` output from Claude Code 2.1.252, captured 2026-08-31,
// with the cursor and note field moved to stage the states a test needs to reach. The
// dialog's own structure — the footer, the rules, the option layout — is untouched,
// because that structure is what the code under test reads.

// The picker with the cursor already on the option these tests ask for, so nothing has to
// be navigated before the interesting part.
const pickerFocused = `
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

// The same picker with the note editor holding focus and empty — what the pane shows when
// the note was typed at it and did not arrive.
const pickerNoteEditorOpen = `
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

                                  Notes: Add notes on this design…

───────────────────────────────────────────────────────────────────────────────────────────────────────────
  Chat about this

Enter to select · ↑/↓ to navigate · n to add notes · ctrl+g to edit in Vim · Esc to cancel`

// A different question entirely: what a picker that advanced or was replaced looks like on
// the next read.
const pickerDifferentQuestion = `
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

// The pane once no dialog is up at all.
const idleAfterAnswer = `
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
