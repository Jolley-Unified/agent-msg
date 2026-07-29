#!/usr/bin/env bash
# statusline-trap-test.sh — prove the sidecar writer cleans up when it is killed.
#
# ~/.claude/.ctx collected three zero-byte `<pid>.json.<pid>` files and one complete but
# unrenamed one, all from a single pid inside two minutes. Every non-signal path was
# already covered: jq failing exits non-zero and the `||` arm removes the temp; mv failing
# does the same. What was not covered was death by signal between the redirect opening the
# temp file and the mv completing — and no amount of exit-status handling reaches that.
#
# So this kills the writer in exactly that window and checks the directory afterwards.
# Sweeping up the four files on disk would have "fixed" nothing.
#
# The writer lives in ~/.claude/scripts/statusline.sh, outside this repo, so the function
# is extracted from wherever STATUSLINE points and exercised in isolation.
set -uo pipefail

STATUSLINE="${STATUSLINE:-$HOME/.claude/scripts/statusline.sh}"

if [[ ! -f "$STATUSLINE" ]]; then
    echo "skip: no statusline at $STATUSLINE"
    exit 0
fi
if ! grep -q '^write_ctx_sidecar()' "$STATUSLINE"; then
    echo "skip: $STATUSLINE has no write_ctx_sidecar"
    exit 0
fi

W="$(mktemp -d "${TMPDIR:-/tmp}/statusline-trap.XXXXXX")"
trap 'rm -rf "$W"' EXIT
mkdir -p "$W/ctx" "$W/stub"

sed -n '/^write_ctx_sidecar()/,/^}/p' "$STATUSLINE" > "$W/fn.sh"

# A jq that stalls, so the kill lands in the window that matters: after the redirect has
# created and truncated the temp file, before anything has been renamed into place.
#
# Two seconds, not thirty. Non-interactive bash defers a signal until the foreground child
# returns, so the `wait` below sits out however long this sleeps — and the window only has
# to outlast the 100ms poll that detects the temp file.
cat > "$W/stub/jq" <<'STUB'
#!/usr/bin/env bash
sleep 2
STUB
chmod +x "$W/stub/jq"

cat > "$W/runner.sh" <<RUNNER
CTX_SIDECAR_DIR="$W/ctx"
source "$W/fn.sh"
write_ctx_sidecar '{"session_id":"trap-test","context_window":{"used_percentage":42}}'
RUNNER

PATH="$W/stub:$PATH" bash "$W/runner.sh" &
writer=$!

# Wait for the temp file to appear — that is the writer being inside the window.
for _ in $(seq 40); do
    compgen -G "$W/ctx/*.json.*" > /dev/null && break
    sleep 0.1
done

if ! compgen -G "$W/ctx/*.json.*" > /dev/null; then
    kill "$writer" 2>/dev/null
    echo "FAIL  the writer never opened a temp file; the test proved nothing"
    exit 1
fi

kill -TERM "$writer" 2>/dev/null
wait "$writer" 2>/dev/null

leftover=$(compgen -G "$W/ctx/*.json.*" || true)
if [[ -n "$leftover" ]]; then
    echo "FAIL  killed mid-write and the temp file survived:"
    printf '        %s\n' $leftover
    exit 1
fi

echo "ok    killed mid-write, no temp file left behind"
echo
echo "1 passed, 0 failed"
