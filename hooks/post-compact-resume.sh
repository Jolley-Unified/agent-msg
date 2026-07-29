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
CONSUMED_DIR="$HANDOFF_DIR/.consumed"
CTX_DIR="$HOME/.claude/.ctx"
LOG="${AGENT_MSG_CTX_LOG:-$HOME/.claude/.ctx/guard.log}"

# Decisions go to the event log, alongside the guard's and every send's, so the whole loop
# is answerable from one file — `self-compact` tells the agent to watch that file, and this
# hook is what finishes the cycle it is watching for. The prose log survives only for the
# one case the binary cannot record, namely the binary being missing.
log() { printf '%s %s\n' "$(date +%FT%T)" "$*" >> "$LOG" 2>/dev/null || true; }
event() { # outcome reason
    [[ -n "${AGENT_MSG:-}" ]] || return 0
    "$AGENT_MSG" event --kind resume --outcome "$1" --reason "$2" \
        --session "$session_id" --handoff "$handoff" >/dev/null 2>&1 || true
}

input=$(cat 2>/dev/null || true)
session_id=$(printf '%s' "$input" | jq -r '.session_id // empty' 2>/dev/null)
[[ -n "$session_id" ]] || exit 0

AGENT_MSG="${AGENT_MSG_BIN:-$(command -v agent-msg 2>/dev/null)}"
handoff="$HANDOFF_DIR/$session_id.md"

# No handoff means this compaction was not ours — someone ran /compact by hand. Injecting
# a resume instruction there would be an unwanted interruption.
[[ -s "$handoff" ]] || exit 0

# ...but "a handoff exists" is not the same as "a handoff is waiting to be used", because
# nothing ever retired the file. A session that ran the guard once kept its handoff
# forever, so every later manual /compact re-injected a resume against a document that
# might be days old — and cleared a live guard file on the way past.
#
# So consumption is stamped. The stamp holds the handoff's mtime, which makes the file's
# own content its version: the same document is consumed once, and a freshly written one
# is a new handoff that gets consumed again.
# BSD stat first, GNU second, and each answer is checked for being a number rather than
# trusted for exiting 0. GNU stat reads -f as --file-system, where %m means nothing to it:
# it prints "?" and exits successfully, because the statfs call worked. Taking that as the
# mtime would stamp the literal string "?", which then matches every future handoff and
# wedges the session at an idle prompt forever.
#
# The version is mtime *and* size, not mtime alone: mtime has one-second resolution, so a
# handoff rewritten in the same second as the last consumption would read as already
# consumed and the session would never be resumed.
handoff_mtime=$(stat -f '%m-%z' "$handoff" 2>/dev/null)
[[ "$handoff_mtime" =~ ^[0-9]+-[0-9]+$ ]] || handoff_mtime=$(stat -c '%Y-%s' "$handoff" 2>/dev/null)
[[ "$handoff_mtime" =~ ^[0-9]+-[0-9]+$ ]] || {
    handoff_mtime=""
    event "stat-failed" "cannot read the handoff mtime; consumption will not be stamped"
}
stamp="$CONSUMED_DIR/$session_id"
if [[ -n "$handoff_mtime" && -f "$stamp" ]]; then
    consumed=""
    read -r consumed < "$stamp" 2>/dev/null || true
    if [[ "$consumed" == "$handoff_mtime" ]]; then
        event "already-consumed" "this handoff was used by an earlier compaction"
        exit 0
    fi
fi

if [[ -z "$AGENT_MSG" ]]; then
    log "session=$session_id — agent-msg not on PATH, cannot resume"
    exit 0
fi

# One line on purpose — injected newlines come back collapsed, running words together.
message="[context guard] Your context was just compacted. You wrote yourself a handoff before it happened: read ${handoff} now and resume from it. Continue the work described there — you do not need to re-derive what the handoff already tells you, and you do not need to check in before continuing unless the handoff says so."

if [[ -n "${TMUX_PANE:-}" ]]; then
    addressing=(--self)
else
    # --session-id does the pid join in the binary, where the session registry already
    # lives. The hook used to read a pid straight out of $CTX_DIR/$PPID.json without
    # checking whose session that file described, which is how a resume could land in a
    # stranger's pane; it then grew a validation step that duplicated a lookup agent-msg
    # can simply do properly.
    addressing=(--session-id "$session_id")
fi

# Stamped before the send, not after: the send is detached and its outcome is not knowable
# here, and a resume that goes out twice is worse than one that has to be re-run by hand.
# The write is checked. An unwritable stamp turns "exactly once" back into "every time",
# and the whole point of stamping is that nobody finds that out by watching a session get
# resumed twice.
if [[ -n "$handoff_mtime" ]]; then
    if ! { mkdir -p "$CONSUMED_DIR" && printf '%s\n' "$handoff_mtime" > "$stamp"; } 2>/dev/null; then
        event "stamp-failed" "could not write $stamp; this handoff can be consumed again"
    fi
fi

# Clearing the guard lets the next threshold crossing arm again, now that this cycle has
# completed. Leaving it set would suppress the following handoff. It happens here, past
# every check above, so a compaction this hook declines to act on cannot disarm a session.
rm -f "$CTX_DIR/$session_id.guard" 2>/dev/null || true

# No --timeout: 300s is the detach default, and restating it here is the fourth copy of a
# number that C6 exists to keep in one place.
"$AGENT_MSG" send "${addressing[@]}" --raw --detach "$message"

event "resume-requested" "handoff consumed; resume send detached"
exit 0
