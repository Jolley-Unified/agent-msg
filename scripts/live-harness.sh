#!/usr/bin/env bash
# live-harness.sh — exercise agent-msg against a real Claude Code session.
#
# The unit tests pin what agent-msg believes about a pane. This pins what actually happens
# when it writes to one, which is where the interesting failures live: setsid missing on
# macOS, a paste that renders inline instead of as a chip, two senders interleaving. Every
# one of those passed the unit suite.
#
# Costs real tokens — it drives a real agent. Keep the prompts trivial.
#
# Usage:
#   scripts/live-harness.sh [rounds]     # default 20 delivery rounds
#
# Environment:
#   KEEP_SESSION=1   leave the scratch tmux session up for inspection afterwards
set -uo pipefail

ROUNDS="${1:-20}"
SESSION="am-harness-$$"
WORKDIR="${TMPDIR:-/tmp}/am-harness-$$"
BIN="${AGENT_MSG_BIN:-}"

pass=0 fail=0
ok()   { printf '  \033[32mPASS\033[0m %s\n' "$1"; pass=$((pass + 1)); }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; fail=$((fail + 1)); }
info() { printf '\n\033[1m%s\033[0m\n' "$1"; }

cleanup() {
    if [[ "${KEEP_SESSION:-0}" != "1" ]]; then
        tmux kill-session -t "$SESSION" 2>/dev/null
        rm -rf "$WORKDIR" 2>/dev/null
    else
        printf '\nscratch session left running: tmux attach -t %s\n' "$SESSION"
    fi
}
trap cleanup EXIT

command -v tmux >/dev/null || { echo "tmux is required"; exit 1; }
command -v claude >/dev/null || { echo "claude is required"; exit 1; }

if [[ -z "$BIN" ]]; then
    BIN="$WORKDIR/agent-msg"
    mkdir -p "$WORKDIR"
    ( cd "$(dirname "$0")/.." && go build -o "$BIN" . ) || { echo "build failed"; exit 1; }
fi
mkdir -p "$WORKDIR"

target="$SESSION:0.0"

# interrupt_count counts interrupt notices currently on screen.
#
# Counted rather than tested for presence: earlier checks deliberately press Escape, and a
# notice one of them caused stays in the scrollback where a later check would read it as
# its own failure.
interrupt_count() {
    tmux capture-pane -p -t "$target" 2>/dev/null | grep -c "Interrupted"
}

# refuses runs a command expected to refuse, and reports whether it both exited non-zero
# and said which rule fired.
#
# The output is captured before it is matched, never piped into grep. `set -o pipefail`
# makes a pipeline inherit the refusing binary's non-zero exit, so `$BIN send … | grep
# refus` reports failure exactly when the refusal worked — a check that is loudest when
# the property it guards is intact.
refuses() {
    local out rc
    out=$("$@" 2>&1)
    rc=$?
    (( rc != 0 )) && grep -qi "refus" <<<"$out"
}

# capture_prompt returns what the pane currently shows in its input area.
capture_prompt() {
    tmux capture-pane -p -t "$target" 2>/dev/null | awk '/^❯/{last=$0} END{print last}'
}

# wait_idle blocks until Claude Code itself reports the session as idle.
#
# Deliberately not the spinner: a busy session frequently renders no spinner at all, which
# is the whole reason this tool consults the session registry. Gating the harness on the
# screen would mean racing the very ambiguity the product exists to resolve — the next send
# lands on a session that is still working, waits, and times out looking like a defect.
wait_idle() {
    local deadline=$((SECONDS + ${1:-180}))
    while (( SECONDS < deadline )); do
        [[ "$("$BIN" list 2>/dev/null | awk -v t="$target" '$1 == t {print $3}')" == "idle" ]] && return 0
        sleep 2
    done
    return 1
}

info "starting scratch Claude Code session ($SESSION)"
tmux new-session -d -s "$SESSION" -x 200 -y 50 -c "$WORKDIR" \
    "claude --dangerously-skip-permissions"
# A fresh session in an unseen directory can open a first-run dialog (trust prompt, the
# Chrome-extension offer). Escape dismisses those; without this the harness sits waiting
# for a status line that will not appear until someone answers.
deadline=$((SECONDS + 180))
until tmux capture-pane -p -t "$target" 2>/dev/null | grep -q 'ctx:'; do
    (( SECONDS < deadline )) || {
        echo "session never came up. last frame:"
        tmux capture-pane -p -t "$target" 2>/dev/null | tail -12
        exit 1
    }
    frame=$(tmux capture-pane -p -t "$target" 2>/dev/null)
    if grep -qi "I trust this folder" <<<"$frame"; then
        # Matched on the option text rather than the prose around it. The prose is copy and
        # has been reworded once already; when the match misses, the Esc fallback below
        # answers this dialog "No, exit" and kills the session this is trying to start.
        #
        # Enter alone is not safe either — the cursor starts on "No, exit". So move to the
        # affirmative option, confirm the cursor is on it, and only then confirm. The
        # directory is a scratch dir this script just created.
        tmux send-keys -t "$target" Down
        sleep 1
        if tmux capture-pane -p -t "$target" | grep -q "❯ *Yes, I trust this folder"; then
            tmux send-keys -t "$target" Enter
        fi
    elif grep -qiE 'esc to (cancel|keep)' <<<"$frame"; then
        tmux send-keys -t "$target" Escape
    fi
    sleep 3
done
pane_pid=$(tmux list-panes -t "$target" -F '#{pane_pid}')
echo "  pane_pid=$pane_pid"

info "1. session registry is joined to the pane"
# Asserted only once the session reports itself idle. The status line appears a beat
# before the pane settles into its resting layout, so checking on first sight of "ctx:"
# races the UI rather than testing anything.
wait_idle 120
tui=$("$BIN" list 2>/dev/null | awk -v t="$target" '$1 == t {print $2}')
if [[ "$tui" == "claude-code" ]]; then
    ok "pane is recognised as claude-code"
else
    bad "pane reported TUI '$tui', want claude-code"
fi
if [[ -f "$HOME/.claude/sessions/$pane_pid.json" ]]; then
    ok "registry entry found by pane pid"
else
    bad "no registry entry for pid $pane_pid"
fi

info "2. delivery to an idle target ($ROUNDS consecutive rounds)"
delivered=0 corrupted=0
for i in $(seq 1 "$ROUNDS"); do
    if "$BIN" send -t "$target" --raw --timeout 180 "Reply with only: OK$i" >/dev/null 2>&1; then
        delivered=$((delivered + 1))
    fi
    wait_idle 90
    prompt=$(capture_prompt)
    # Asserting our own message is gone, rather than that the prompt is empty. Claude Code
    # draws a suggested next message once the buffer clears — and having just watched a
    # numbered series go past, what it suggests is the next one in the series. That is its
    # UI, not something the send left behind; only our text reappearing means residue.
    if [[ "$prompt" == *"OK$i"* ]]; then
        corrupted=$((corrupted + 1))
        echo "    round $i left its own message in the prompt: $prompt"
    fi
done
if (( delivered == ROUNDS )); then ok "$delivered/$ROUNDS delivered"; else bad "$delivered/$ROUNDS delivered"; fi
if (( corrupted == 0 )); then ok "prompt buffer clean after every round"; else bad "$corrupted/$ROUNDS rounds left prompt residue"; fi

info "3. a busy target is waited for, not interrupted"
interrupts_before=$(interrupt_count)
"$BIN" send -t "$target" --raw --timeout 180 "Count slowly from 1 to 15, one number per line." >/dev/null 2>&1
sleep 4
start=$SECONDS
if "$BIN" send -t "$target" --raw --timeout 180 "Reply with only: AFTER" >/dev/null 2>&1; then
    waited=$((SECONDS - start))
    ok "delivered after waiting ${waited}s for the turn to finish"
    if (( $(interrupt_count) > interrupts_before )); then
        bad "the running turn was interrupted"
    else
        ok "running turn was not interrupted"
    fi
else
    bad "send to a busy target failed"
fi
wait_idle 120

info "4. typed prompt content survives a send"
tmux send-keys -t "$target" -l "a half-written thought"
sleep 2
"$BIN" send -t "$target" --raw --timeout 180 "Reply with only: RESTORED" >/dev/null 2>&1
sleep 3
if capture_prompt | grep -q "a half-written thought"; then
    ok "user's in-progress text was restored"
else
    bad "user's in-progress text was lost: $(capture_prompt)"
fi
tmux send-keys -t "$target" Escape
wait_idle 90

info "5. a dialog is refused"
# The rewind menu is the sharpest case: the session registry reports this one as idle,
# so refusing it depends entirely on the scrape.
tmux send-keys -t "$target" Escape; sleep 1; tmux send-keys -t "$target" Escape; sleep 2
if tmux capture-pane -p -t "$target" | grep -qi "rewind"; then
    if refuses "$BIN" send -t "$target" --raw --timeout 5 "this must not be delivered"; then
        ok "send into the rewind menu was refused"
    else
        bad "send into the rewind menu was NOT refused"
    fi
    tmux send-keys -t "$target" Escape; sleep 1
else
    echo "  (could not open the rewind menu; skipping)"
fi

info "6. a question picker is refused by send and answered by answer"
# The dialog `answer` exists for, and the one prefix+e is most likely to meet: unlike the
# rewind menu it is raised by the agent's own work, so it turns up mid-task. send must go
# on refusing it now that a verb exists which answers it.
wait_idle 120
"$BIN" send -t "$target" --raw --timeout 180 \
    'Call the AskUserQuestion tool with ONE question: header "Fruit", question "Pick a fruit", options "Apple" and "Banana", each with a description AND a short preview. Do nothing else.' \
    >/dev/null 2>&1
deadline=$((SECONDS + 120))
until tmux capture-pane -p -t "$target" | grep -q "n to add notes"; do
    (( SECONDS < deadline )) || break
    sleep 3
done
if tmux capture-pane -p -t "$target" | grep -q "n to add notes"; then
    # --transport tmux, because that is the path with the refusal on it. The peer socket
    # queues into a session sitting on a dialog by design: a queued message cannot answer
    # one. prefix+e sends "/exit", a slash command, which forces this same path.
    if refuses "$BIN" send -t "$target" --transport tmux --raw --timeout 5 "must not be typed"; then
        ok "send into a question picker was refused"
    else
        bad "send into a question picker was NOT refused — prefix+e would answer dialogs"
    fi
    if refuses "$BIN" send -t "$target" --raw --timeout 5 "/exit"; then
        ok "the slash command prefix+e sends was refused"
    else
        bad "'/exit' into a question picker was NOT refused"
    fi

    if "$BIN" answer -t "$target" "Banana" --note "only if it is ripe" 2>&1 | grep -q "Banana"; then
        ok "answer relayed the option and its note"
    else
        bad "answer failed against a live question picker"
    fi
    sleep 3
    if tmux capture-pane -p -t "$target" | grep -q "→ Banana"; then
        ok "the session recorded the option, not a notes-only answer"
    else
        bad "the session did not record Banana as the chosen option"
    fi
else
    echo "  (could not raise a question picker; skipping)"
fi
wait_idle 120

info "7. concurrent senders do not interleave"
wait_idle 90
interrupts_before=$(interrupt_count)
for i in 1 2 3; do
    "$BIN" send -t "$target" --raw --timeout 90 "Reply with only: C$i" >/dev/null 2>&1 &
done
wait
sleep 3
if (( $(interrupt_count) > interrupts_before )); then
    bad "concurrent sends interrupted a turn"
else
    ok "concurrent sends serialized cleanly"
fi

info "results"
printf '  %d passed, %d failed\n' "$pass" "$fail"
(( fail == 0 ))
