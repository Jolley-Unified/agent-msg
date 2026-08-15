package peer

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// socketDir is short by necessity: a unix socket path is capped near 104 bytes, and the
// per-test TempDir names blow through that.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "peer")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// listen stands in for a Claude Code session, returning the one line it receives.
func listen(t *testing.T) (string, <-chan string) {
	t.Helper()
	path := filepath.Join(socketDir(t), "peer.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	lines := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		lines <- line
	}()
	return path, lines
}

func receive(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case line := <-lines:
		return line
	case <-time.After(2 * time.Second):
		t.Fatal("listener received nothing")
		return ""
	}
}

// The recipient dispatches on the frame's own fields, so each one is a contract: a v1
// frame with the wrong type or priority is accepted by the socket and then ignored.
func TestSendWritesOneNewlineTerminatedV1Frame(t *testing.T) {
	path, lines := listen(t)
	if err := Send(path, "agent-msg", "the body"); err != nil {
		t.Fatalf("send: %v", err)
	}

	line := receive(t, lines)
	if !strings.HasSuffix(line, "\n") {
		t.Fatal("frame must be newline-terminated")
	}

	var frame struct {
		MsgV     int    `json:"msgV"`
		MsgID    string `json:"msg_id"`
		Type     string `json:"type"`
		Priority string `json:"priority"`
		From     string `json:"from"`
		Message  struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		t.Fatalf("frame is not JSON: %v", err)
	}
	if frame.MsgV != 1 || frame.Type != "user" || frame.Priority != "next" ||
		frame.Message.Role != "user" || frame.From != Address {
		t.Fatalf("frame fields off contract: %+v", frame)
	}
	if len(frame.MsgID) != 36 {
		t.Fatalf("want a uuid-shaped id, got %q", frame.MsgID)
	}
}

// Without a from-mode the recipient holds the message for a human to approve, which for
// an unattended sender is indistinguishable from never delivering it.
func TestSendCarriesFromModeAndBody(t *testing.T) {
	path, lines := listen(t)
	if err := Send(path, "agent-msg", "PR watch note"); err != nil {
		t.Fatalf("send: %v", err)
	}

	var frame struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(receive(t, lines)), &frame); err != nil {
		t.Fatalf("frame is not JSON: %v", err)
	}
	content := frame.Message.Content
	for _, want := range []string{
		`from-mode="` + Mode + `"`,
		`from-name="agent-msg"`,
		"PR watch note",
		"</cross-session-message>",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
}

// Every socket file in /tmp/cc-socks outlives its process, so dialing a dead one is the
// common case and has to error rather than block.
func TestSendErrorsOnDeadSocket(t *testing.T) {
	path := filepath.Join(socketDir(t), "gone.sock")
	if err := Send(path, "agent-msg", "hello"); err == nil {
		t.Fatal("want an error dialing a socket that was never bound")
	}
}
