#!/usr/bin/env bash
# ctx-guard.sh — Stop hook. Notices the context window filling up and asks the agent to
# hand off to itself before compacting.
#
# Runs at the end of every turn in every session, so it stays cheap: a couple of small
# reads and some arithmetic, no network and no subprocess fan-out. Every exit is 0 —
# a broken guard must never break the turn it is observing.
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
session_id=$(printf '%s' "$input" | jq -r '.session_id // empty' 2>/dev/null)

# The sidecar is written by statusline.sh keyed on the claude pid, which is this hook's
# parent. Falling back to a scan by session_id covers the case where the hook is invoked
# through a wrapper and $PPID is something else.
sidecar="$CTX_DIR/$PPID.json"
if [[ ! -f "$sidecar" && -n "$session_id" ]]; then
    sidecar=$(grep -ls "\"session_id\":\"$session_id\"" "$CTX_DIR"/*.json 2>/dev/null | head -1)
fi
[[ -f "${sidecar:-}" ]] || exit 0

read -r pct sid pane_pid < <(jq -r '[(.used_percentage // 0), (.session_id // ""), (.pid // 0)] | @tsv' \
    "$sidecar" 2>/dev/null | tr '\t' ' ')
[[ -n "${pct:-}" ]] || exit 0

# Integer compare; the sidecar carries a float.
pct_int=${pct%%.*}
pct_int=${pct_int:-0}
(( pct_int >= THRESHOLD )) || exit 0

[[ -n "${sid:-}" ]] || sid="$session_id"
[[ -n "$sid" ]] || exit 0

guard="$CTX_DIR/$sid.guard"
now=$(date +%s)
last_fired=0 last_pct=0 fires=0
if [[ -f "$guard" ]]; then
    # `read` reports failure on a short or empty file, which must not abort the hook —
    # a truncated state file should re-arm the guard, not disable it.
    read -r last_fired last_pct fires < "$guard" 2>/dev/null || true
fi
last_fired=${last_fired:-0}; last_pct=${last_pct:-0}; fires=${fires:-0}
[[ "$last_fired" =~ ^[0-9]+$ ]] || last_fired=0
[[ "$last_pct" =~ ^[0-9]+$ ]] || last_pct=0
[[ "$fires" =~ ^[0-9]+$ ]] || fires=0

(( now - last_fired < COOLDOWN )) && exit 0

# Stop re-arming when compaction is not buying headroom. Without this the guard fires,
# the context does not drop, and the next turn fires it again — a compaction loop that
# burns tokens and throws away context each time round.
if (( fires >= MAX_FIRES && pct_int >= last_pct )); then
    log "session=$sid pct=$pct_int fires=$fires — not helping, standing down"
    exit 0
fi

handoff="$HANDOFF_DIR/$sid.md"
mkdir -p "$HANDOFF_DIR" 2>/dev/null || exit 0
printf '%s %s %s\n' "$now" "$pct_int" "$((fires + 1))" > "$guard" 2>/dev/null || exit 0

# Deliberately one line. Newlines injected into the prompt do not survive intact —
# they come out collapsed, gluing the last word of a line to the first word of the next —
# so the message is written to read correctly as a single run of text.
message="[context guard] This session is at ${pct_int}% of its context window, so hand off to yourself before continuing. Step 1: write a handoff document to ${handoff}, addressed to a version of you that has lost this conversation entirely — what the task is, what you have established, what you were in the middle of, which files and commands matter, and what the next concrete step is; prefer specifics (file paths, exact commands, decisions already made and why) over summary. Step 2: run the command 'self-compact'. Step 3: after compaction you will be handed ${handoff} and asked to pick up from it. Do this now, before starting any new work."

AGENT_MSG="${AGENT_MSG_BIN:-$(command -v agent-msg 2>/dev/null)}"
if [[ -z "$AGENT_MSG" ]]; then
    log "session=$sid pct=$pct_int — agent-msg not on PATH, cannot inject"
    exit 0
fi

# The hook runs as a child of the claude process, so it inherits $TMUX_PANE and --self
# names the right pane. --pid covers the case where it doesn't, using the pid the sidecar
# recorded.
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

log "session=$sid pct=$pct_int fires=$((fires + 1)) — handoff requested"
exit 0
