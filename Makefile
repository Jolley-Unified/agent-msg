BINARY := agent-msg
MODULE := github.com/joshuajolley/agent-msg
BINDIR := $(shell if [ -n "$$GOPATH" ]; then echo "$$GOPATH/bin"; else echo "$$HOME/go/bin"; fi)

.PHONY: build test hook-test statusline-test live-test install clean

build:
	go build -o $(BINARY) .

test: hook-test statusline-test
	go test ./... -v -count=1

# The hooks are where the identity bugs lived, and none of them is reachable from Go.
# Hermetic: its own HOME, its own sidecar directory, and a shim that records sends rather
# than injecting them — so it is cheap enough to sit inside `make test`, unlike live-test.
hook-test: build
	./scripts/hook-test.sh

# The sidecar writer lives in ~/.claude/scripts/statusline.sh, outside this repo. The test
# skips cleanly when it is not there, so this is safe to keep in the default target.
statusline-test:
	./scripts/statusline-trap-test.sh

# Drives a real Claude Code session. Costs tokens, so it stays out of `make test`.
# Hands the harness the binary `build` just produced rather than letting it compile its own.
live-test: build
	AGENT_MSG_BIN=$(CURDIR)/$(BINARY) ./scripts/live-harness.sh

# self-compact ships alongside the binary. It is meant to be a bare command an agent can
# run without knowing anything about agent-msg, which only holds if it is on PATH too.
install: build
	install -d $(BINDIR)
	install -m 0755 $(BINARY) $(BINDIR)/$(BINARY)
	install -m 0755 bin/self-compact $(BINDIR)/self-compact
	@echo "installed $(BINARY) and self-compact to $(BINDIR)"

clean:
	rm -f $(BINARY)
