package messenger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshuajolley/agent-msg/internal/session"
)

// writeRegistry plants a registry entry for this process, which is by definition alive.
func writeRegistry(t *testing.T, entry map[string]any) *session.Store {
	t.Helper()
	dir := t.TempDir()
	pid := os.Getpid()
	entry["pid"] = pid
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal entry: %v", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.json", pid))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	return session.NewStore(dir)
}

func contextFor(t *testing.T, opts SendOptions, entry map[string]any) *sendContext {
	t.Helper()
	sc := &sendContext{opts: opts, result: &SendResult{}}
	if entry != nil {
		sc.sessions = writeRegistry(t, entry)
		sc.sessionPID = os.Getpid()
	} else {
		sc.sessions = session.NewStore(t.TempDir())
	}
	return sc
}

func peerable() map[string]any {
	return map[string]any{
		"peerProtocol":        1,
		"messagingSocketPath": "/tmp/cc-socks/nonexistent.sock",
		"status":              "busy",
	}
}

// A slash command reaches the TUI's input interception only as keystrokes, so it must
// never be routed to the socket however peerable the target is.
func TestPeerTargetRefusesSlashCommand(t *testing.T) {
	sc := contextFor(t, SendOptions{Message: "  /compact", Transport: TransportAuto}, peerable())
	sess, reason := sc.peerTarget()
	if sess != nil || reason != "slash command" {
		t.Fatalf("want refusal on slash command, got sess=%v reason=%q", sess, reason)
	}
}

// A protocol this package cannot write is a fallback, not a best-effort v1 frame.
func TestPeerTargetRefusesUnknownProtocol(t *testing.T) {
	entry := peerable()
	entry["peerProtocol"] = 2
	sc := contextFor(t, SendOptions{Message: "hello", Transport: TransportAuto}, entry)
	if _, reason := sc.peerTarget(); !strings.Contains(reason, "protocol 2") {
		t.Fatalf("want protocol refusal, got %q", reason)
	}
}

// A non-Claude pane has no registry entry at all; that is the ordinary tmux case.
func TestPeerTargetRefusesUnregisteredPane(t *testing.T) {
	sc := contextFor(t, SendOptions{Message: "hello", Transport: TransportAuto}, nil)
	if _, reason := sc.peerTarget(); reason != "no session registry entry" {
		t.Fatalf("want registry refusal, got %q", reason)
	}
}

func TestPeerTargetAcceptsPeerableSession(t *testing.T) {
	sc := contextFor(t, SendOptions{Message: "hello", Transport: TransportAuto}, peerable())
	sess, reason := sc.peerTarget()
	if sess == nil || reason != "" {
		t.Fatalf("want acceptance, got sess=%v reason=%q", sess, reason)
	}
}

// --transport peer is a caller saying "socket or nothing"; silently typing instead would
// defeat the reason to ask.
func TestTrySendPeerDoesNotFallBackWhenPeerRequired(t *testing.T) {
	sc := contextFor(t, SendOptions{Message: "hello", Transport: TransportPeer}, nil)
	done, err := sc.trySendPeer()
	if !done || err == nil {
		t.Fatalf("want a settled failure, got done=%v err=%v", done, err)
	}
}

// A dead socket under auto is exactly the state /tmp/cc-socks accumulates; it has to
// reach the keystroke path rather than fail the send.
func TestTrySendPeerFallsBackWhenSocketIsDead(t *testing.T) {
	sc := contextFor(t, SendOptions{Message: "hello", Transport: TransportAuto, Raw: true}, peerable())
	done, err := sc.trySendPeer()
	if done || err != nil {
		t.Fatalf("want fallthrough, got done=%v err=%v", done, err)
	}
	if sc.result.Transport != "" {
		t.Fatalf("a failed peer attempt must not claim the transport, got %q", sc.result.Transport)
	}
}
