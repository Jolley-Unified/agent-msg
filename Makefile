BINARY := agent-msg
MODULE := github.com/joshuajolley/agent-msg

.PHONY: build test install clean

build:
	go build -o $(BINARY) .

test:
	go test ./... -v -count=1

install: build
	cp $(BINARY) $(GOPATH)/bin/ 2>/dev/null || cp $(BINARY) ~/go/bin/

clean:
	rm -f $(BINARY)
