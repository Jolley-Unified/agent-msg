BINARY := agent-msg
MODULE := github.com/joshuajolley/agent-msg
BINDIR := $(shell if [ -n "$$GOPATH" ]; then echo "$$GOPATH/bin"; else echo "$$HOME/go/bin"; fi)

.PHONY: build test live-test install clean

build:
	go build -o $(BINARY) .

test:
	go test ./... -v -count=1

# Drives a real Claude Code session. Costs tokens, so it stays out of `make test`.
live-test: build
	./scripts/live-harness.sh

# self-compact ships alongside the binary. It is meant to be a bare command an agent can
# run without knowing anything about agent-msg, which only holds if it is on PATH too.
install: build
	install -d $(BINDIR)
	install -m 0755 $(BINARY) $(BINDIR)/$(BINARY)
	install -m 0755 bin/self-compact $(BINDIR)/self-compact
	@echo "installed $(BINARY) and self-compact to $(BINDIR)"

clean:
	rm -f $(BINARY)
