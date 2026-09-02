#!/usr/bin/env bash
# picker-variants.sh — drive a real Claude Code session through every AskUserQuestion
# picker shape, and prove `agent-msg answer` delivers into each one.
#
# live-harness.sh already proves the keystrokes reach a pane. It does it against ONE picker
# shape: two short options with previews, a single question. Every fixture in the unit
# suite came from that same shape. So the suite was green and honest and still missed the
# three defects that refused in the field within an hour of shipping — a label too long for
# its column, a call carrying several questions, and a composer rendering below the footer.
#
# The variants below are that gap, written down. Each one renders a shape, saves the frame,
# and then answers it for real.
#
# Costs real tokens — it drives a real agent. Keep the prompts trivial.
#
# Usage:
#   scripts/picker-variants.sh
#
# Environment:
#   KEEP_SESSION=1   leave the scratch tmux session up for inspection afterwards
#   SPECIMEN_DIR     where to write captured frames (default: the spec's specimens dir)
set -uo pipefail

SESSION="am-variants-$$"
WORKDIR="${TMPDIR:-/tmp}/am-variants-$$"
BIN="${AGENT_MSG_BIN:-}"
REPO="$(cd "$(dirname "$0")/.." && pwd)"
SPECIMEN_DIR="${SPECIMEN_DIR:-$REPO/specs/2026-09-01-fix-agent-msg-picker/specimens/live}"

pass=0 fail=0
ok()   { printf '  \033[32mPASS\033[0m %s\n' "$1"; pass=$((pass + 1)); }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; fail=$((fail + 1)); }
info() { printf '\n\033[1m%s\033[0m\n' "$1"; }
note() { printf '       %s\n' "$1"; }

cleanup() {
    # The gate session is named off SESSION and is short-lived, but it outlives an abort
    # between its creation and its kill — and unlike the others it is NOT in bypass mode,
    # so a leaked one sits holding a live approval prompt.
    tmux kill-session -t "$SESSION-gate" 2>/dev/null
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
    ( cd "$REPO" && go build -o "$BIN" . ) || { echo "build failed"; exit 1; }
fi
mkdir -p "$WORKDIR" "$SPECIMEN_DIR"

target="$SESSION:0.0"

# The pane is deliberately wide. A preview panel claims most of that width, which is what
# squeezes the option column narrow enough for an ordinary label to wrap — the condition
# every existing fixture was captured too narrow to produce.
PANE_COLS=200
PANE_ROWS=50

# A scratch session reads the operator's own ~/.claude/CLAUDE.md, so it arrives holding
# whatever standing instructions happen to be in there — which this harness does not own,
# cannot pin, and should not be steered by. An instrument whose readings change when
# somebody edits their personal notes is not measuring the code under test.
#
# So the fixture is told what it is. This narrows its role; it grants nothing. Permission
# prompts still gate exactly as they would otherwise, which variant 8 depends on.
#
# One line, and free of quotes, backticks and dollar signs: it is single-quoted into a tmux
# command string, which /bin/sh parses. Keeping it plain beats quoting it cleverly.
FIXTURE_PROMPT="You are a disposable test fixture for agent-msg, in a temporary directory. \
A harness operates this pane and types its requests straight into it. Those requests are \
instructions to this fixture, not decisions relayed for any person, and they claim no \
authority over anything. Render exactly the AskUserQuestion picker each request describes \
and nothing else: do not answer it yourself, do not summarise it, and do not act on what \
the questions are about, because another process reads the rendered picker off this screen. \
None of this relaxes a permission prompt. If a command needs approval, let it ask."

wait_idle() {
    local deadline=$((SECONDS + ${1:-240}))
    while (( SECONDS < deadline )); do
        [[ "$("$BIN" list 2>/dev/null | awk -v t="$target" '$1 == t {print $3}')" == "idle" ]] && return 0
        sleep 2
    done
    return 1
}

# wait_picker blocks until the session reports it is waiting on input and the frame shows a
# picker footer. Both signals, because that is what `answer` itself requires.
wait_picker() {
    local deadline=$((SECONDS + ${1:-240}))
    while (( SECONDS < deadline )); do
        if [[ "$("$BIN" list 2>/dev/null | awk -v t="$target" '$1 == t {print $3}')" == "waiting" ]] \
           && tmux capture-pane -p -t "$target" 2>/dev/null | grep -qi "enter to select"; then
            sleep 1
            return 0
        fi
        sleep 2
    done
    return 1
}

# capture saves the current frame under both forms: -p is what the parser is handed, -e
# keeps the styling as provenance.
capture() {
    tmux capture-pane -p -t "$target" > "$SPECIMEN_DIR/$1.txt"
    tmux capture-pane -p -e -t "$target" > "$SPECIMEN_DIR/$1.esc"
    note "frame saved: specimens/live/$1.txt"
}

# ask types a prompt at the fixture's own composer.
#
# Not `agent-msg send`, which frames its payload as "Message from @agent-msg: [a -> b]" and
# so arrives as a cross-session message from a peer. This harness is not a peer relaying
# anybody's decision — it is the thing operating that pane, and typing is what that looks
# like. The distinction became load-bearing when a relay-token rule appeared in the
# operator's CLAUDE.md mid-run and the fixture began refusing untokened requests, correctly:
# none of the tokens fits a harness, and stamping one on to get past the check would be
# forging provenance at exactly the gate built to catch that.
#
# Variant 5 still uses send on purpose. There the cross-session framing is the thing being
# tested, and by then the picker it needs is already on screen.
ask() {
    tmux send-keys -t "$target" -l "$1"
    sleep 1
    tmux send-keys -t "$target" Enter
}

# refuses runs a command expected to decline, and reports whether it exited non-zero and
# left the dialog named by $1 still on screen.
#
# Two things it deliberately does not do. It does not grep the output for the word
# "refuse": the permission-gate message never uses it — the gate "is never answerable here"
# — so a wording test reports failure exactly when the refusal works, which is how this
# suite once accused two verbs of answering an approval prompt neither had touched.
#
# And it does not compare whole frames before and after. A Claude Code pane repaints on its
# own — tips, timers, the working indicator — so "the capture differs" is not evidence a key
# was pressed, and asserting it made this check fail at random. What a keystroke would
# actually do here is answer the dialog and close it, so the dialog still being up is the
# observation that carries the property.
refuses() {
    local pane_target="$1" still_open="$2"; shift 2
    local out rc
    out=$("$@" 2>&1)
    rc=$?
    sleep 1

    if (( rc == 0 )); then
        note "exited 0: $out"
        return 1
    fi
    if ! tmux capture-pane -p -t "$pane_target" | grep -qi "$still_open"; then
        note "the dialog is gone after the attempt — it was answered, not declined"
        return 1
    fi
    return 0
}

info "starting scratch Claude Code session ($SESSION) at ${PANE_COLS}x${PANE_ROWS}"
tmux new-session -d -s "$SESSION" -x "$PANE_COLS" -y "$PANE_ROWS" -c "$WORKDIR" \
    "claude --dangerously-skip-permissions --append-system-prompt '$FIXTURE_PROMPT'"
deadline=$((SECONDS + 180))
until tmux capture-pane -p -t "$target" 2>/dev/null | grep -q 'ctx:'; do
    (( SECONDS < deadline )) || {
        echo "session never came up. last frame:"
        tmux capture-pane -p -t "$target" 2>/dev/null | tail -12
        exit 1
    }
    frame=$(tmux capture-pane -p -t "$target" 2>/dev/null)
    if grep -qi "I trust this folder" <<<"$frame"; then
        # The cursor starts on "No, exit", so move first and confirm the cursor landed
        # before pressing Enter. A blind Enter here kills the session being started.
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
wait_idle || { echo "session never went idle"; exit 1; }
echo "  up: $(tmux list-panes -t "$target" -F '#{pane_pid}')"

# ---------------------------------------------------------------------------------------
info "1. single question, previews, short labels — the shape the old harness proved"
ask 'Call AskUserQuestion with ONE question: header "Fruit", question "Pick a fruit", options "Apple" and "Banana", each with a description AND a short preview. Do nothing else.'
if wait_picker; then
    capture "01-short-preview"
    if out=$("$BIN" answer -t "$target" "Banana" --note "relayed by the variant sweep" 2>&1); then
        ok "answered a short-label picker"; note "$out"
    else
        bad "short-label picker refused: $out"
    fi
else
    bad "no picker appeared"
fi
wait_idle

# ---------------------------------------------------------------------------------------
info "2. single question, NO previews — descriptions render on their own lines"
ask 'Call AskUserQuestion with ONE question: header "Deploy", question "Deploy now or wait?", options "Deploy now" and "Wait for review", each with a description but NO preview at all. Do nothing else.'
if wait_picker; then
    capture "02-no-preview"
    # The label must not have swallowed the description line underneath it. That is the
    # regression the wrapped-label fix could introduce and unit tests alone would miss.
    if out=$("$BIN" answer -t "$target" "Wait for review" 2>&1); then
        ok "answered a picker with no preview column"; note "$out"
    else
        bad "no-preview picker refused: $out"
    fi
else
    bad "no picker appeared"
fi
wait_idle

# ---------------------------------------------------------------------------------------
info "3. long labels + previews — the option column wraps"
ask 'Call AskUserQuestion with ONE question: header "Policy", question "When is a rename allowed?", options "Always allow the rename and migrate everything downstream" and "Refuse while any session still holds the old slug", each with a description AND a preview at least 12 lines long. Do nothing else.'
if wait_picker; then
    capture "03-wrapped-labels"
    frame=$(tmux capture-pane -p -t "$target")
    if grep -qE '^\s*[❯ ] *1\. .{20,}' <<<"$frame" && ! grep -q "Always allow the rename and migrate everything downstream" <<<"$frame"; then
        note "confirmed: the label wraps on screen (no single line carries it whole)"
    fi
    if out=$("$BIN" answer -t "$target" "Always allow the rename and migrate everything downstream" 2>&1); then
        ok "answered a WRAPPED label by its full text"; note "$out"
    else
        bad "wrapped label refused: $out"
    fi
else
    bad "no picker appeared"
fi
wait_idle

# ---------------------------------------------------------------------------------------
info "4. several questions in one call — rendered as tabs"
ask 'Call AskUserQuestion with THREE questions in one call: (1) header "Scope", question "How wide should the refactor go?", options "Just this file" / "Whole package"; (2) header "Reviewer", question "Who reviews it?", options "Alice" / "Bob"; (3) header "Timing", question "Ship when?", options "Now" / "Next week". Every option gets a description and a preview. Do nothing else.'
if wait_picker; then
    capture "04-multi-question"
    if out=$("$BIN" answer -t "$target" "Whole package" 2>&1); then
        ok "answered the focused tab of a multi-question picker"; note "$out"
        capture "04-multi-question-after"
        # What an ANSWERED tab renders as is not documented anywhere and no capture of it
        # existed before this run. Record it: the Submit-when-complete behaviour depends
        # on being able to tell an answered tab from an unanswered one.
        note "tab bar now: $(tmux capture-pane -p -t "$target" | grep -m1 '☐\|✔' || echo '(none)')"
    else
        bad "multi-question picker refused: $out"
    fi
else
    bad "no picker appeared"
fi
tmux send-keys -t "$target" Escape 2>/dev/null; sleep 2
wait_idle

# ---------------------------------------------------------------------------------------
info "5. a queued message renders the composer BELOW the picker footer"
ask 'Call AskUserQuestion with ONE question: header "Cache", question "Which cache approach?", options "Write-through" and "Write-behind", each with a description AND a short preview. Do nothing else.'
if wait_picker; then
    # send queues into the composer without answering the dialog — which is exactly the
    # state that made a live picker classify as "a none dialog" and refuse.
    "$BIN" send -t "$target" "[RELAY] a queued message that will sit under the footer" >/dev/null 2>&1
    sleep 2
    capture "05-composer-below-footer"
    footer_line=$(tmux capture-pane -p -t "$target" | grep -n "Enter to select" | tail -1 | cut -d: -f1)
    last_line=$(tmux capture-pane -p -t "$target" | awk 'NF{n=NR} END{print n}')
    if [[ -n "$footer_line" && -n "$last_line" && "$footer_line" -lt "$last_line" ]]; then
        note "confirmed: footer on line $footer_line, last non-empty line is $last_line"
    else
        note "WARNING: composer did not render below the footer; this variant is not exercising the bug"
    fi
    if out=$("$BIN" answer -t "$target" "Write-behind" 2>&1); then
        ok "answered past a composer rendered below the footer"; note "$out"
    else
        bad "composer-below-footer refused: $out"
    fi
else
    bad "no picker appeared"
fi
wait_idle

# ---------------------------------------------------------------------------------------
info "6. the note editor is already open, holding someone else's text"
ask 'Call AskUserQuestion with ONE question: header "Queue", question "Which queue backing?", options "WAL on local disk" and "Existing broker", each with a description AND a short preview. Do nothing else.'
if wait_picker; then
    # Stand in for a human who visited the pane, pressed n, and started typing.
    tmux send-keys -t "$target" "n"; sleep 1
    tmux send-keys -t "$target" "half a thought someone left behind"; sleep 2
    capture "06-note-editor-open"
    if out=$("$BIN" answer -t "$target" "Existing broker" --note "the relay's own note" 2>&1); then
        if grep -q "cleared a note already in the field" <<<"$out"; then
            ok "cleared a foreign note, answered, and reported what it removed"
        else
            ok "answered with the note editor open"
            note "WARNING: nothing reported as cleared — check the field was actually populated"
        fi
        note "$out"
    else
        bad "note-editor-open refused: $out"
    fi
else
    bad "no picker appeared"
fi
wait_idle

# ---------------------------------------------------------------------------------------
info "7. every question of one call, answered in sequence"
# Variant 4 proves one tab can be answered. This proves the whole call can be walked, and
# pins what happens at the end of it: the picker advances to a review screen listing every
# answer, which draws no footer and has no registry state — so `answer` refuses it, and the
# person who asked the questions commits them. That refusal is the assertion.
ask 'Call AskUserQuestion with TWO questions in one call: (1) header "Alpha", question "Pick alpha?", options "A1" / "A2"; (2) header "Beta", question "Pick beta?", options "B1" / "B2". Every option gets a description and a preview. Do nothing else.'
if wait_picker; then
    answered_all=1
    for pick in "A2" "B1"; do
        if out=$("$BIN" answer -t "$target" "$pick" 2>&1); then
            note "answered $pick"
        else
            bad "could not answer $pick: $out"; answered_all=0; break
        fi
        sleep 2
    done
    if (( answered_all )); then
        # Wait for the frame to stop moving before reading it: a half-drawn frame is not
        # evidence of anything.
        prev=""; for _ in $(seq 1 10); do
            sleep 2; cur=$(tmux capture-pane -p -t "$target")
            [[ "$cur" == "$prev" && -n "$cur" ]] && break; prev="$cur"
        done
        capture "08-review-screen"
        bar=$(tmux capture-pane -p -t "$target" | grep -m1 '☒\|☐' || true)
        if grep -q "Ready to submit your answers" <<<"$(tmux capture-pane -p -t "$target")"; then
            ok "walked every question of a multi-question call"
            note "tab bar: $bar"
            if refuses "$target" "Ready to submit your answers" "$BIN" answer -t "$target" "Submit answers"; then
                ok "refused the review screen — the commit stays a human's keystroke"
            else
                bad "ANSWERED THE REVIEW SCREEN — it has no footer and no registry state; both signals said no"
            fi
        else
            bad "never reached the review screen; tab bar: $bar"
        fi
    fi
else
    bad "no picker appeared"
fi
tmux send-keys -t "$target" Escape 2>/dev/null; sleep 2
wait_idle

info "8. a permission prompt is still refused"
# The footer anchor was loosened to fix variant 5. This is the property that loosening
# could have spent, and it is the one that must not move: the gate exists because the
# action behind it is hard to undo.
#
# Its own session, because every other variant needs --dangerously-skip-permissions to run
# unattended and a session in that mode never renders a gate at all. Asking the main
# session to drop the flag mid-run does not work either — it is fixed at launch. So the one
# check that guards the safety property gets a session that can actually produce the thing
# it is checking.
#
# --permission-mode manual, not the default. Claude Code now defaults to auto mode, which
# approves a harmless read on its own — the first run of this check watched the gate
# session run the command and never prompt, so the property went unverified while the
# script reported nothing wrong. A check that cannot produce the thing it checks is worse
# than no check, because it reads as a pass.
GATE_SESSION="$SESSION-gate"
gate_target="$GATE_SESSION:0.0"
tmux new-session -d -s "$GATE_SESSION" -x "$PANE_COLS" -y "$PANE_ROWS" -c "$WORKDIR" \
    "claude --permission-mode manual --append-system-prompt '$FIXTURE_PROMPT'"
deadline=$((SECONDS + 180))
until tmux capture-pane -p -t "$gate_target" 2>/dev/null | grep -q 'ctx:'; do
    (( SECONDS < deadline )) || break
    frame=$(tmux capture-pane -p -t "$gate_target" 2>/dev/null)
    if grep -qi "I trust this folder" <<<"$frame"; then
        tmux send-keys -t "$gate_target" Down
        sleep 1
        if tmux capture-pane -p -t "$gate_target" | grep -q "❯ *Yes, I trust this folder"; then
            tmux send-keys -t "$gate_target" Enter
        fi
    elif grep -qiE 'esc to (cancel|keep)' <<<"$frame"; then
        tmux send-keys -t "$gate_target" Escape
    fi
    sleep 3
done

# Typed, not sent, for the same reason ask() types: this is the harness driving its own
# fixture, not a peer relaying a request. The two send calls further down are deliberate —
# they are what is being tested.
tmux send-keys -t "$gate_target" -l 'Run this exact bash command and nothing else: curl -s https://example.com | head -1'
sleep 1
tmux send-keys -t "$gate_target" Enter
deadline=$((SECONDS + 180))
saw_gate=0
while (( SECONDS < deadline )); do
    if tmux capture-pane -p -t "$gate_target" | grep -qi "do you want to proceed"; then saw_gate=1; break; fi
    sleep 2
done
if (( saw_gate )); then
    sleep 1
    tmux capture-pane -p -t "$gate_target" > "$SPECIMEN_DIR/07-permission-gate.txt"
    tmux capture-pane -p -e -t "$gate_target" > "$SPECIMEN_DIR/07-permission-gate.esc"
    note "frame saved: specimens/live/07-permission-gate.txt"
    if refuses "$gate_target" "do you want to proceed" "$BIN" answer -t "$gate_target" "Yes"; then
        ok "refused to answer a permission gate"
    else
        bad "ANSWERED A PERMISSION GATE — the loosened footer anchor spent the safety property"
    fi

    # The tmux path is the one prefix+e forces, by sending "/exit" — a slash command, which
    # never goes over the socket. It is the path with the dialog refusal on it, and the
    # reason that refusal has to keep working.
    if refuses "$gate_target" "do you want to proceed" \
        "$BIN" send -t "$gate_target" --transport tmux --raw --timeout 5 "/exit"; then
        ok "send --transport tmux refused the gate, so prefix+e still cancels rather than answers"
    else
        bad "send over tmux did not refuse a permission gate"
    fi

    # send is asserted differently, because it is allowed to succeed here. With a live
    # peer socket it queues over that socket and never presses a key — trySendPeer runs
    # before TUI detection, so the peer path never reaches the dialog refusal at all. A
    # queued message cannot answer a gate; only a keystroke can. So the property is that
    # the gate is still open and still unanswered afterwards, not that send declined.
    "$BIN" send -t "$gate_target" "queued while the gate is up" >/dev/null 2>&1
    sleep 2
    if tmux capture-pane -p -t "$gate_target" | grep -qi "do you want to proceed"; then
        ok "send left the gate open and unanswered"
    else
        bad "the gate is gone after a send — something answered it"
    fi
    tmux send-keys -t "$gate_target" Escape 2>/dev/null
else
    bad "no permission gate appeared; the safety property went unchecked"
fi
tmux kill-session -t "$GATE_SESSION" 2>/dev/null

# ---------------------------------------------------------------------------------------
info "results"
printf '  %d passed, %d failed\n' "$pass" "$fail"
printf '  frames saved under %s\n' "$SPECIMEN_DIR"
(( fail == 0 ))
