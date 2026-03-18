#!/bin/bash
set -e

echo "=== agent-msg test suite ==="
echo ""

# Unit tests
echo "--- Unit tests ---"
go test ./... -v -count=1
echo ""

# Build binary
echo "--- Build ---"
go build -o agent-msg .
echo "Built agent-msg binary"
echo ""

# Integration: list command (only if inside tmux)
if [ -n "$TMUX" ]; then
    echo "--- Integration: list command ---"
    ./agent-msg list
    echo ""

    echo "--- Integration: dry-run send ---"
    # Find any CC pane to test against
    TARGET=$(./agent-msg list 2>/dev/null | grep "claude-code" | grep "idle" | head -1 | awk '{print $1}')
    if [ -n "$TARGET" ]; then
        ./agent-msg send -t "$TARGET" --dry-run "integration test message"
        echo ""
    else
        echo "SKIP: no idle claude-code pane found for dry-run test"
    fi
else
    echo "SKIP: not inside tmux, skipping integration tests"
fi

# Cleanup
rm -f agent-msg

echo ""
echo "=== All tests passed ==="
