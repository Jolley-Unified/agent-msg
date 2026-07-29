#!/usr/bin/env bash
# ctx-guard.sh — Stop hook. Notices the context window filling up and asks the agent to
# hand off to itself before compacting.
#
# The decision used to live here, in three regex-validated integers and a fire counter
# that disarmed sessions for complying too slowly. It now lives in `agent-msg guard`,
# where it can be tested against a real incident timeline instead of by watching the fleet.
# What is left is the part that genuinely belongs in a hook: find the binary, hand it the
# payload, and never break the turn being observed.
#
# Configuration is read by `agent-msg guard` itself, from the same environment:
#   AGENT_MSG_CTX_THRESHOLD        percent that triggers a handoff (default 33)
#   AGENT_MSG_CTX_COOLDOWN         seconds between asks for one session (default 300)
#   AGENT_MSG_CTX_REQUEST_TTL      seconds an unanswered ask suppresses the next (default 900)
#   AGENT_MSG_CTX_COMPLIANCE_TTL   seconds to wait for a compaction once the handoff exists (default 3600)
#   AGENT_MSG_CTX_SEND_TIMEOUT     seconds the detached request waits for the pane (default 120)
#   AGENT_MSG_CTX_DISABLE          set to 1 to turn the guard off entirely
set -uo pipefail

[[ "${AGENT_MSG_CTX_DISABLE:-0}" == "1" ]] && exit 0

AGENT_MSG="${AGENT_MSG_BIN:-$(command -v agent-msg 2>/dev/null)}"
[[ -n "$AGENT_MSG" ]] || exit 0

# $PPID is the claude process. Passing it matters: this script is claude's child, but the
# binary is *this script's* child, so it cannot work out the right pid for itself.
"$AGENT_MSG" guard --pid "$PPID" >/dev/null 2>&1 || true
exit 0
