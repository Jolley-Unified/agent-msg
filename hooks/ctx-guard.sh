#!/usr/bin/env bash
# ctx-guard.sh — Stop hook. Notices the context window filling up and asks the agent to
# hand off to itself before compacting.
#
# Runs at the end of every turn in every session, so it stays cheap: a couple of small
# reads and some arithmetic, no network and no subprocess fan-out. Every exit is 0 —
# a broken guard must never break the turn it is observing.
#
# Which sidecar to believe is `agent-msg ctx resolve`'s job, not this script's. It is one
# process start in place of a jq read and a glob across the whole directory, and it is the
# only thing that validates the sidecar against the session id Claude Code supplied.
#
# It does not compact anything itself. Writing a useful handoff is a judgement call only
# the agent can make, so the guard's whole job is to inject the instruction; the agent
# writes the document and calls self-compact.
#
# Configuration (environment):
#   AGENT_MSG_CTX_THRESHOLD   percent that triggers a handoff (default 33)
#   AGENT_MSG_CTX_COOLDOWN    seconds between triggers for one session (default 300)
#   AGENT_MSG_CTX_MAX_FIRES   give up after this many unhelpful triggers (default 3)
#   AGENT_MSG_CTX_DISABLE     set to 1 to turn the guard off entirely
#
# Failure handling is explicit rather than trapped. An `trap ... ERR` that exits 0 makes
# the hook unbreakable and undebuggable in equal measure: it swallowed a real bug here
# (a `read` from an empty state file aborting the whole hook) and reported success.
set -uo pipefail

[[ "${AGENT_MSG_CTX_DISABLE:-0}" == "1" ]] && exit 0

THRESHOLD="${AGENT_MSG_CTX_THRESHOLD:-33}"
COOLDOWN="${AGENT_MSG_CTX_COOLDOWN:-300}"
MAX_FIRES="${AGENT_MSG_CTX_MAX_FIRES:-3}"

CTX_DIR="$HOME/.claude/.ctx"
HANDOFF_DIR="$HOME/.claude/handoffs"
LOG="${AGENT_MSG_CTX_LOG:-$HOME/.claude/.ctx/guard.log}"

log() { printf '%s %s\n' "$(date +%FT%T)" "$*" >> "$LOG" 2>/dev/null || true; }

input=$(cat 2>/dev/null || true)

# Claude Code hands the hook the session id it is running for. That is the identity, and
# the only one: this used to be read back out of whichever sidecar a pid lookup found,
# which meant a stale or recycled pid could make one session's Stop hook adopt another
# session's name — and spend its cooldown and its fire budget.
sid=$(printf '%s' "$input" | jq -r '.session_id // empty' 2>/dev/null)
[[ -n "$sid" ]] || exit 0

AGENT_MSG="${AGENT_MSG_BIN:-$(command -v agent-msg 2>/dev/null)}"
if [[ -z "$AGENT_MSG" ]]; then
    log "session=$sid — agent-msg not on PATH, cannot evaluate"
    exit 0
fi

# `ctx resolve` validates the sidecar against the session id above, prefers a live and
# recent one over glob order, and reports what it settled on. Exit 3 means this session
# has no sidecar at all, which is ordinary and silent; anything else is a real fault and
# says so on stderr.
resolved=$("$AGENT_MSG" ctx resolve --session-id "$sid" --pid "$PPID" 2>/dev/null)
rc=$?
if (( rc != 0 )); then
    (( rc == 3 )) || log "session=$sid — ctx resolve failed (exit $rc)"
    exit 0
fi
IFS=$'\t' read -r sidecar pane_pid alive age pct_int source <<< "$resolved"
[[ -n "${pct_int:-}" ]] || exit 0

# Where the sidecar came from, how stale it is, and whether its process still exists —
# recorded on every decision below, so a bad read is counted instead of invisible.
provenance="sidecar=$sidecar age=${age}s alive=$alive source=$source"

(( pct_int >= THRESHOLD )) || exit 0

# A sidecar whose process has exited describes a session that has stopped moving. This
# session plainly has not — it is running this hook — so the percentage belongs to a
# previous incarnation and firing on it would be firing on fiction.
if [[ "$alive" != "true" ]]; then
    log "session=$sid pct=$pct_int $provenance — sidecar's process is gone, not firing"
    exit 0
fi

guard="$CTX_DIR/$sid.guard"
now=$(date +%s)
last_fired=0 last_pct=0 fires=0
if [[ -f "$guard" ]]; then
    # `read` reports failure on a short or empty file, which must not abort the hook —
    # a truncated state file should re-arm the guard, not disable it.
    read -r last_fired last_pct fires < "$guard" 2>/dev/null || true
fi
[[ "$last_fired" =~ ^[0-9]+$ ]] || last_fired=0
[[ "$last_pct" =~ ^[0-9]+$ ]] || last_pct=0
[[ "$fires" =~ ^[0-9]+$ ]] || fires=0

(( now - last_fired < COOLDOWN )) && exit 0

# Stop re-arming when compaction is not buying headroom. Without this the guard fires,
# the context does not drop, and the next turn fires it again — a compaction loop that
# burns tokens and throws away context each time round.
if (( fires >= MAX_FIRES && pct_int >= last_pct )); then
    log "session=$sid pct=$pct_int fires=$fires $provenance — not helping, standing down"
    exit 0
fi

handoff="$HANDOFF_DIR/$sid.md"
mkdir -p "$HANDOFF_DIR" 2>/dev/null || exit 0
printf '%s %s %s\n' "$now" "$pct_int" "$((fires + 1))" > "$guard" 2>/dev/null || exit 0

# Deliberately one line. Newlines injected into the prompt do not survive intact —
# they come out collapsed, gluing the last word of a line to the first word of the next —
# so the message is written to read correctly as a single run of text.
message="[context guard] This session is at ${pct_int}% of its context window, so hand off to yourself before continuing. Step 1: write a handoff document to ${handoff}, addressed to a version of you that has lost this conversation entirely — what the task is, what you have established, what you were in the middle of, which files and commands matter, and what the next concrete step is; prefer specifics (file paths, exact commands, decisions already made and why) over summary. Step 2: run the command 'self-compact'. Step 3: after compaction you will be handed ${handoff} and asked to pick up from it. Do this now, before starting any new work."

# The hook runs as a child of the claude process, so it inherits $TMUX_PANE and --self
# names the right pane. --pid covers the case where it doesn't, using the pid from the
# sidecar that was just validated as this session's.
if [[ -n "${TMUX_PANE:-}" ]]; then
    addressing=(--self)
else
    addressing=(--pid "$pane_pid")
fi

# Detached: this hook sits on the turn-completion path, and the send deliberately waits
# for the pane to go idle before injecting. nohup, not setsid — setsid is Linux-only and
# absent on macOS, where it fails silently into a discarded stderr.
nohup "$AGENT_MSG" send "${addressing[@]}" --raw --timeout 120 "$message" >/dev/null 2>&1 &
disown 2>/dev/null || true

log "session=$sid pct=$pct_int fires=$((fires + 1)) $provenance — handoff requested"
exit 0
