#!/usr/bin/env bash
# post-compact-resume.sh — PostCompact hook. Hands the agent back its handoff document
# and tells it to carry on.
#
# This exists because a compacted session does not resume by itself: it lands at an idle
# prompt and waits. Something has to start the next turn, and the Stop hook cannot — Stop
# does not fire after a compaction. PostCompact does.
#
# Every exit is 0. A session that has just compacted is in a fine state to sit idle; it is
# not in a fine state to have its hook abort the turn.
set -uo pipefail

[[ "${AGENT_MSG_CTX_DISABLE:-0}" == "1" ]] && exit 0

HANDOFF_DIR="$HOME/.claude/handoffs"
CTX_DIR="$HOME/.claude/.ctx"
LOG="${AGENT_MSG_CTX_LOG:-$HOME/.claude/.ctx/guard.log}"

log() { printf '%s %s\n' "$(date +%FT%T)" "$*" >> "$LOG" 2>/dev/null || true; }

input=$(cat 2>/dev/null || true)
session_id=$(printf '%s' "$input" | jq -r '.session_id // empty' 2>/dev/null)
[[ -n "$session_id" ]] || exit 0

handoff="$HANDOFF_DIR/$session_id.md"

# No handoff means this compaction was not ours — someone ran /compact by hand. Injecting
# a resume instruction there would be an unwanted interruption.
[[ -s "$handoff" ]] || exit 0

# Clearing the guard lets the next threshold crossing arm again, now that this cycle has
# completed. Leaving it set would suppress the following handoff.
rm -f "$CTX_DIR/$session_id.guard" 2>/dev/null || true

AGENT_MSG="${AGENT_MSG_BIN:-$(command -v agent-msg 2>/dev/null)}"
if [[ -z "$AGENT_MSG" ]]; then
    log "session=$session_id — agent-msg not on PATH, cannot resume"
    exit 0
fi

# One line on purpose — injected newlines come back collapsed, running words together.
message="[context guard] Your context was just compacted. You wrote yourself a handoff before it happened: read ${handoff} now and resume from it. Continue the work described there — you do not need to re-derive what the handoff already tells you, and you do not need to check in before continuing unless the handoff says so."

if [[ -n "${TMUX_PANE:-}" ]]; then
    addressing=(--self)
else
    pane_pid=$(jq -r '.pid // empty' "$CTX_DIR/$PPID.json" 2>/dev/null)
    [[ -n "$pane_pid" ]] || { log "session=$session_id — cannot address own pane"; exit 0; }
    addressing=(--pid "$pane_pid")
fi

# nohup, not setsid — setsid does not exist on macOS and fails silently when stderr is
# discarded, which looks exactly like a send that worked.
nohup "$AGENT_MSG" send "${addressing[@]}" --raw --timeout 300 "$message" >/dev/null 2>&1 &
disown 2>/dev/null || true

log "session=$session_id — resume injected from $handoff"
exit 0
