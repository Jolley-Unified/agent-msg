package profile

import "testing"

// Verbatim capture of an AskUserQuestion picker, Claude Code 2.1.252 at 107 columns,
// 2026-08-31. The same frame `agent-msg answer` was built against.
const askUserQuestionPane = `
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

// send must refuse this dialog, and must go on refusing it now that a verb exists which
// answers it. tmux-claude-restart.sh (tmux prefix+e) relies on the refusal: it sends
// "/exit" to cancel a pane, and typing that into an open picker does not cancel anything —
// it answers it, picking whatever option the keystrokes land on. send-keys cannot tell the
// difference, which is why the refusal lives here and not in the caller.
//
// If this test ever fails, prefix+e has started silently answering dialogs.
func TestAskUserQuestionPickerIsRefusedForInjection(t *testing.T) {
	obs, _ := cc.Observe(askUserQuestionPane)
	if obs.State.AcceptsInput() {
		t.Fatalf("Observe.State = %s, which accepts injected input; "+
			"typing into this dialog would answer it", obs.State)
	}
}

// The picker replaces the status line a pane is normally recognised by, so recognising the
// dialog's own chrome is what keeps the pane reaching the guard that refuses it. Without
// this, the picker reads as "not Claude Code at all" and the refusal is never consulted.
func TestAskUserQuestionPickerIsStillRecognisedAsClaudeCode(t *testing.T) {
	if _, ok := cc.Observe(askUserQuestionPane); !ok {
		t.Error("Observe() ok = false on a pane showing a question picker")
	}
}
