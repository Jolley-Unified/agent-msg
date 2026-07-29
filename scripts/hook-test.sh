#!/usr/bin/env bash
# hook-test.sh — hermetic tests for the two hook scripts.
#
# The Go suite covers sidecar resolution; this covers what the hooks do with it. That is
# not a distinction without a difference: every defect this cycle fixed lived in the shell
# — an identity read from the wrong file, a handoff consumed twice, a resume addressed
# from an unvalidated pid — and none of them is reachable from Go.
#
# Nothing here touches the real ~/.claude or tmux. Each case gets its own HOME, and
# `agent-msg send` is a shim that records its arguments instead of injecting anything;
# `agent-msg guard` runs for real, against the case's own sidecar and registry directories.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(dirname "$HERE")"
HOOKS="$REPO/hooks"
REAL_BIN="${AGENT_MSG_BIN:-$REPO/agent-msg}"

if [[ ! -x "$REAL_BIN" ]]; then
    echo "no agent-msg binary at $REAL_BIN — run 'make build' first" >&2
    exit 1
fi

# post-compact-resume.sh addresses itself with --self when TMUX_PANE is set. Unsetting it
# puts the --session-id path under test instead, which is the one worth exercising: it is
# what replaced the unvalidated pid lookup that could inject into a stranger's pane.
# (ctx-guard.sh no longer reads TMUX_PANE at all — it passes --pid and lets the binary
# address the send by session id.)
unset TMUX_PANE

WORK="$(mktemp -d "${TMPDIR:-/tmp}/agent-msg-hook-test.XXXXXX")"

passed=0
failed=0
CASE=""

ok()   { printf '  ok    %s\n' "$1"; passed=$((passed + 1)); }
bad()  { printf '  FAIL  %s\n' "$1"; failed=$((failed + 1)); }
check() { if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1 (got '$2', want '$3')"; fi; }

# A pid that is definitely not running: started, reaped, and never waited on again.
dead_pid() {
    local p
    ( exit 0 ) &
    p=$!
    wait "$p" 2>/dev/null
    printf '%s' "$p"
}

# A dead pid whose *filename* sorts before the given one (default: ours).
#
# ReadDir returns names in lexical order, so "which sidecar wins" is only a real question
# when the stale one is the one a naive first-match would reach first. A randomly-assigned
# dead pid lands on either side and the case passes half the time for the wrong reason —
# which is how a glob-order regression survived this check.
earlier_dead_pid() { # [reference_pid]
    local ref=${1:-$$} p
    for p in $(seq 10000 10120) $(seq 1000 1120); do
        [[ "$p" < "$ref" ]] || continue
        kill -0 "$p" 2>/dev/null || { printf '%s' "$p"; return 0; }
    done
    return 1
}

# A live process that is not this script, so the sidecar for it cannot be found by the
# $PPID hint. Killed when the run ends.
LIVE_HELPERS=()
#
# Its output is redirected: a background child started inside a command substitution
# inherits the substitution's pipe, and the parent then blocks on EOF until that child
# exits — a 120-second hang for a pid lookup.
live_helper_pid() {
    sleep 120 >/dev/null 2>&1 &
    LIVE_HELPERS+=("$!")
    printf '%s' "$!"
}
cleanup_helpers() { local p; for p in "${LIVE_HELPERS[@]:-}"; do [[ -n "$p" ]] && kill "$p" 2>/dev/null; done; }
trap 'cleanup_helpers; rm -rf "$WORK"' EXIT

# new_case builds an isolated HOME with a send-recording agent-msg shim on it.
new_case() {
    printf '%s\n' "$1"
    CASE="$WORK/case-$((passed + failed + 1))-$RANDOM"
    mkdir -p "$CASE/home/.claude/.ctx" "$CASE/home/.claude/handoffs" "$CASE/home/.claude/sessions" "$CASE/bin"
    : > "$CASE/sends"
    : > "$CASE/log"
    : > "$CASE/events.jsonl"

    cat > "$CASE/bin/agent-msg" <<SHIM
#!/usr/bin/env bash
if [[ "\${1:-}" == "send" ]]; then
    printf '%s\n' "\$*" >> "$CASE/sends"
    exit 0
fi
exec "$REAL_BIN" "\$@"
SHIM
    chmod +x "$CASE/bin/agent-msg"
}

# sidecar writes one statusline-shaped document, plus the session-registry entry Claude
# Code would have written for the same pid. Both are needed: a sidecar is only believed
# when the registry agrees that pid still belongs to that session, which is what keeps a
# reissued pid from passing as alive. Age is in seconds before now.
sidecar() { # pid session_id pct age
    local now
    now=$(date +%s)
    printf '{"pid":%d,"session_id":"%s","used_percentage":%s,"context_window_size":1000000,"cwd":"/tmp","updated_at":%d}\n' \
        "$1" "$2" "$3" "$((now - ${4:-5}))" > "$CASE/home/.claude/.ctx/$1.json"
    registry "$1" "$2"
}

# registry writes the ~/.claude/sessions/<pid>.json entry. Called on its own to make the
# registry disagree with a sidecar — the recycled-pid case.
registry() { # pid session_id
    printf '{"pid":%d,"sessionId":"%s","status":"idle","cwd":"/tmp"}\n' \
        "$1" "$2" > "$CASE/home/.claude/sessions/$1.json"
}

# run_hook feeds a hook the payload Claude Code would.
#
# No pipeline and no subshell: both would fork, and the hook's $PPID has to be this
# script's pid for the sidecar named after it to be the one the hook looks up first.
run_hook() { # script session_id
    printf '{"session_id":"%s","hook_event_name":"Stop"}' "$2" > "$CASE/stdin.json"
    HOME="$CASE/home" \
    AGENT_MSG_BIN="$CASE/bin/agent-msg" \
    AGENT_MSG_CTX_LOG="$CASE/log" \
    AGENT_MSG_EVENT_LOG="$CASE/events.jsonl" \
        bash "$1" < "$CASE/stdin.json"
}

# sends counts the recorded sends, waiting for at least `want` of them to show up — the
# hook detaches, so a send lands a moment after the hook returns. `want` of 0 settles
# briefly and then counts, which is what makes "no send" an assertion rather than a race
# the test happens to win.
sends() { # want
    local want=$1 deadline=$((SECONDS + 3)) n=0
    while :; do
        n=$(grep -c . "$CASE/sends" 2>/dev/null)
        n=${n:-0}
        (( n >= want )) && break
        (( SECONDS < deadline )) || break
        sleep 0.1
    done
    # Settle before reporting, so "one send" is an equality rather than a lower bound.
    # Returning the instant the count reaches `want` cannot distinguish one send from two,
    # and a duplicated request is the exact defect class this suite exists to catch.
    sleep 0.5
    n=$(grep -c . "$CASE/sends" 2>/dev/null)
    printf '%s' "${n:-0}"
}

logged() { grep -qF "$1" "$CASE/log"; }

# The guard's decisions go to the event log now, not to guard.log: every evaluation is
# recorded there with its outcome and reason, which is the whole point of the log.
evented() { grep -qF "$1" "$CASE/events.jsonl"; }
events() { grep -c . "$CASE/events.jsonl" 2>/dev/null || printf '0'; }

SID="11111111-2222-3333-4444-555555555555"
OTHER="99999999-8888-7777-6666-555555555555"

echo "=== ctx-guard.sh ==="

new_case "guard: fires on a live sidecar over the threshold"
sidecar "$$" "$SID" 44 5
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "one send" "$(sends 1)" "1"
check "guard file keyed on the stdin session id" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "yes"
if evented '"sidecar":"' && evented '"sidecar_alive":true' && evented '"sidecar_source":"pid"' \
   && evented '"sidecar_age_s"'; then
    ok "event records which sidecar was read, its age and its liveness"
else
    bad "event is missing sidecar provenance: $(cat "$CASE/events.jsonl")"
fi
if evented '"outcome":"fired"' && evented '"reason":"'; then
    ok "the decision and its reason are recorded"
else
    bad "no named decision in the event log: $(cat "$CASE/events.jsonl")"
fi

# Not firing is a decision, and it used to leave no trace at all — so "the guard chose not
# to" and "the guard never ran" were the same observation. End-state 2: every evaluation
# is recorded, including the boring ones.
new_case "guard: stays quiet below the threshold, but says so"
sidecar "$$" "$SID" 12 5
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"
check "one event" "$(events)" "1"
if evented '"outcome":"below-threshold"' && evented '"reason":"'; then
    ok "the quiet evaluation is recorded with a reason"
else
    bad "a below-threshold evaluation left no trace: $(cat "$CASE/events.jsonl")"
fi

new_case "guard: a foreign sidecar under our pid must not fire or spend that session's budget"
sidecar "$$" "$OTHER" 90 5
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"
check "no guard file for us" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "no"
check "no guard file for the session we borrowed the sidecar from" \
    "$([[ -f "$CASE/home/.claude/.ctx/$OTHER.guard" ]] && echo yes || echo no)" "no"

new_case "guard: reads the live sidecar, not the stale one, when a session owns both"
if DEAD="$(earlier_dead_pid)"; then
    # Both are over the threshold, so the guard fires either way and the only thing that
    # differs is which number it fired on. "No send" would not distinguish them.
    sidecar "$DEAD" "$SID" 44 64800   # yesterday's process, 18h stale, and sorts first
    sidecar "$$" "$SID" 40 5          # this one
    run_hook "$HOOKS/ctx-guard.sh" "$SID"
    check "one send" "$(sends 1)" "1"
    # Matched on the filename, not the full path: $TMPDIR ends in a slash, so building the
    # expected path by hand yields "//" where Go's filepath.Join has normalized it away.
    if evented '"pct":40' && evented ".ctx/$$.json"; then
        ok "fired on the live sidecar's 40%, not the corpse's 44%"
    else
        bad "wanted pct=40 from .ctx/$$.json, events say: $(cat "$CASE/events.jsonl")"
    fi
else
    bad "could not find a dead pid sorting before $$ — ordering not exercised"
fi

new_case "guard: refuses to fire when the only sidecar's process is gone"
DEAD="$(dead_pid)"
sidecar "$DEAD" "$SID" 44 3600
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"
if evented '"sidecar_alive":false' && evented '"outcome":"stale-sidecar"'; then
    ok "recorded the stale read"
else
    bad "stale read not recorded: $(cat "$CASE/events.jsonl")"
fi

# The case above never reaches the selection rule: --pid $PPID hits on the first try, so
# the directory is never scanned. That only happens when the hint misses — a session
# resumed under a new pid, which is exactly when it owns two sidecars and neither is the
# hook's parent. This is the path where glob order used to decide.
new_case "guard: with no sidecar under our own pid, selection picks the live one"
LIVE="$(live_helper_pid)"
if DEAD="$(earlier_dead_pid "$LIVE")"; then
    sidecar "$DEAD" "$SID" 44 64800   # sorts first, 18h stale, process gone
    sidecar "$LIVE" "$SID" 40 5       # the session's current sidecar, under another pid
    run_hook "$HOOKS/ctx-guard.sh" "$SID"
    check "one send" "$(sends 1)" "1"
    if evented '"pct":40' && evented ".ctx/$LIVE.json" && evented '"sidecar_source":"scan"'; then
        ok "scanned and chose the live sidecar over the one listed first"
    else
        bad "wanted pct=40 from .ctx/$LIVE.json via scan, events say: $(cat "$CASE/events.jsonl")"
    fi
else
    bad "could not find a dead pid sorting before $LIVE — ordering not exercised"
fi

# A pid the OS handed to something else. `kill -0` says alive, and without the registry
# cross-check an 18-hour-old 44% would be fired on as if it were current — and the send
# addressed at whatever pane that pid belongs to now.
new_case "guard: a reissued pid does not resurrect a stale sidecar"
sidecar "$$" "$SID" 44 64800
registry "$$" "$OTHER"   # the registry says this pid is somebody else's now
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"
if evented '"sidecar_alive":false'; then
    ok "counted as a stale read"
else
    bad "reissued pid passed as alive: $(cat "$CASE/events.jsonl")"
fi

new_case "guard: --dry-run decides and records, but sends nothing and arms nothing"
sidecar "$$" "$SID" 44 5
printf '{"session_id":"%s","hook_event_name":"Stop"}' "$SID" > "$CASE/stdin.json"
HOME="$CASE/home" AGENT_MSG_BIN="$CASE/bin/agent-msg" AGENT_MSG_EVENT_LOG="$CASE/events.jsonl" \
    "$REAL_BIN" guard --pid $$ --dry-run < "$CASE/stdin.json" >/dev/null 2>&1
check "no send" "$(sends 0)" "0"
check "no guard state armed" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "no"
check "but the decision is recorded" \
    "$(grep -c '"outcome":"fired-dry-run"' "$CASE/events.jsonl")" "1"

echo "=== post-compact-resume.sh ==="

new_case "resume: injects once, stamps the handoff, clears the guard"
sidecar "$$" "$SID" 20 5
printf 'handoff body\n' > "$CASE/home/.claude/handoffs/$SID.md"
printf '%s 44 1\n' "$(date +%s)" > "$CASE/home/.claude/.ctx/$SID.guard"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "one send" "$(sends 1)" "1"
# Addressing is by session id now. The hook no longer holds a pid at all, which is what
# makes a foreign-pane injection unreachable rather than merely checked for: the id is the
# lookup key, so there is nothing to validate after the fact. What that check used to
# cover is pinned in Go — see TestBySessionID* in internal/session.
check "addressed by session id, not a pid" \
    "$(grep -c -- "--session-id $SID" "$CASE/sends")" "1"
check "the resume is recorded in the shared log" \
    "$(grep -c '"outcome":"resume-requested"' "$CASE/events.jsonl")" "1"
check "consumption stamped" \
    "$([[ -s "$CASE/home/.claude/handoffs/.consumed/$SID" ]] && echo yes || echo no)" "yes"
check "guard cleared" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "no"

# The bug this replaces: a later manual /compact re-injected a resume against a handoff
# from days ago, and cleared a guard file that was doing its job.
printf '%s 44 1\n' "$(date +%s)" > "$CASE/home/.claude/.ctx/$SID.guard"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "second compaction does not re-inject" "$(sends 0)" "1"
check "and does not clear the live guard file" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "yes"
if evented '"kind":"resume"' && evented '"outcome":"already-consumed"' && evented '"reason":"'; then
    ok "said why it declined, in the same log as everything else"
else
    bad "declined without a resume event: $(cat "$CASE/events.jsonl")"
fi

# A rewritten handoff is a new handoff. The version is mtime *and* size, and the size half
# is what makes a same-second rewrite work — so the mtime is pinned back to what it was and
# only the length changes. A `sleep 1` here would let a mtime-only implementation pass,
# which is the limitation the stamp format exists to avoid.
cp -p "$CASE/home/.claude/handoffs/$SID.md" "$CASE/mtime-ref"
printf 'a second handoff, rewritten immediately and at a different length entirely\n' \
    > "$CASE/home/.claude/handoffs/$SID.md"
touch -r "$CASE/mtime-ref" "$CASE/home/.claude/handoffs/$SID.md"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "a handoff rewritten at the same mtime but a new length is consumed again" "$(sends 2)" "2"

new_case "resume: ignores a compaction with no handoff waiting"
sidecar "$$" "$SID" 20 5
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "no send" "$(sends 0)" "0"

printf '\n%d passed, %d failed\n' "$passed" "$failed"
(( failed == 0 ))
