# CLAUDE.md — agent-msg

## Gate

```gate
test: make test
```

- `make test` runs `hook-test`, `statusline-test` and `go test ./...`.
- `make live-test` drives a real Claude Code session and spends tokens, so it is not a gate.
