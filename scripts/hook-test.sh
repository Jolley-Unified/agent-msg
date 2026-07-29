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
# `agent-msg ctx resolve` runs for real, against the case's own sidecar directory.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(dirname "$HERE")"
HOOKS="$REPO/hooks"
REAL_BIN="${AGENT_MSG_BIN:-$REPO/agent-msg}"

if [[ ! -x "$REAL_BIN" ]]; then
    echo "no agent-msg binary at $REAL_BIN — run 'make build' first" >&2
    exit 1
fi

# The hooks inherit TMUX_PANE from the claude process in real life and use it to address
# themselves with --self. Here it must be absent, so the --pid path — the one that has to
# validate whose sidecar it read — is the path under test.
unset TMUX_PANE

WORK="$(mktemp -d "${TMPDIR:-/tmp}/agent-msg-hook-test.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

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
        bash "$1" < "$CASE/stdin.json"
}

# sends counts the recorded sends, waiting for at least `want` of them to show up — the
# hook detaches, so a send lands a moment after the hook returns. `want` of 0 settles
# briefly and then counts, which is what makes "no send" an assertion rather than a race
# the test happens to win.
sends() { # want
    local want=$1 deadline=$((SECONDS + 3)) n=0
    (( want == 0 )) && sleep 0.5
    while :; do
        n=$(grep -c . "$CASE/sends" 2>/dev/null)
        n=${n:-0}
        (( n >= want )) && break
        (( SECONDS < deadline )) || break
        sleep 0.1
    done
    printf '%s' "$n"
}

logged() { grep -qF "$1" "$CASE/log"; }

SID="11111111-2222-3333-4444-555555555555"
OTHER="99999999-8888-7777-6666-555555555555"

echo "=== ctx-guard.sh ==="

new_case "guard: fires on a live sidecar over the threshold"
sidecar "$$" "$SID" 44 5
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "one send" "$(sends 1)" "1"
check "guard file keyed on the stdin session id" \
    "$([[ -f "$CASE/home/.claude/.ctx/$SID.guard" ]] && echo yes || echo no)" "yes"
if logged "sidecar=" && logged "alive=true" && logged "source=pid"; then
    ok "log records which sidecar was read, its age and its liveness"
else
    bad "log is missing sidecar provenance: $(cat "$CASE/log")"
fi

new_case "guard: stays quiet below the threshold"
sidecar "$$" "$SID" 12 5
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"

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
    if logged "pct=40" && logged ".ctx/$$.json"; then
        ok "fired on the live sidecar's 40%, not the corpse's 44%"
    else
        bad "wanted pct=40 from .ctx/$$.json, log says: $(cat "$CASE/log")"
    fi
else
    bad "could not find a dead pid sorting before $$ — ordering not exercised"
fi

new_case "guard: refuses to fire when the only sidecar's process is gone"
DEAD="$(dead_pid)"
sidecar "$DEAD" "$SID" 44 3600
run_hook "$HOOKS/ctx-guard.sh" "$SID"
check "no send" "$(sends 0)" "0"
if logged "alive=false"; then ok "logged the stale read"; else bad "stale read not logged"; fi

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
    if logged "pct=40" && logged ".ctx/$LIVE.json" && logged "source=scan"; then
        ok "scanned and chose the live sidecar over the one listed first"
    else
        bad "wanted pct=40 from .ctx/$LIVE.json via scan, log says: $(cat "$CASE/log")"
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
if logged "alive=false"; then ok "counted as a stale read"; else bad "reissued pid passed as alive"; fi

echo "=== post-compact-resume.sh ==="

new_case "resume: injects once, stamps the handoff, clears the guard"
sidecar "$$" "$SID" 20 5
printf 'handoff body\n' > "$CASE/home/.claude/handoffs/$SID.md"
printf '%s 44 1\n' "$(date +%s)" > "$CASE/home/.claude/.ctx/$SID.guard"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "one send" "$(sends 1)" "1"
check "addressed by the validated pid" \
    "$(grep -c -- "--pid $$" "$CASE/sends")" "1"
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
if logged "already consumed"; then ok "said why it declined"; else bad "declined silently"; fi

# A rewritten handoff is a new handoff — the mtime is the version.
sleep 1
printf 'a second handoff, later in the same session\n' > "$CASE/home/.claude/handoffs/$SID.md"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "a fresh handoff is consumed again" "$(sends 2)" "2"

# Matching session ids does not make a pid ours. The resume hook was reading the liveness
# field and discarding it, so a reissued pid still got a resume aimed at it — the foreign
# pane injection this end-state exists to prevent, surviving inside the fix for it.
new_case "resume: will not inject at a pid the registry no longer says is ours"
sidecar "$$" "$SID" 20 5
registry "$$" "$OTHER"
printf 'handoff body\n' > "$CASE/home/.claude/handoffs/$SID.md"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "no send" "$(sends 0)" "0"
check "handoff left for a run that can address itself" \
    "$([[ -e "$CASE/home/.claude/handoffs/.consumed/$SID" ]] && echo yes || echo no)" "no"

new_case "resume: will not inject when no sidecar of ours can be found"
sidecar "$$" "$OTHER" 20 5
printf 'handoff body\n' > "$CASE/home/.claude/handoffs/$SID.md"
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "no send into a pane we cannot prove is ours" "$(sends 0)" "0"
check "and the handoff is left unconsumed for a run that can" \
    "$([[ -e "$CASE/home/.claude/handoffs/.consumed/$SID" ]] && echo yes || echo no)" "no"

new_case "resume: ignores a compaction with no handoff waiting"
sidecar "$$" "$SID" 20 5
run_hook "$HOOKS/post-compact-resume.sh" "$SID"
check "no send" "$(sends 0)" "0"

printf '\n%d passed, %d failed\n' "$passed" "$failed"
(( failed == 0 ))
