package messenger

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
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

// Standalone peer-only sessions (such as Claude Desktop GUI sessions) have no tmux pane,
// so Send delivers directly over the Unix socket and never falls back to tmux.
func TestSendPeerOnlySessionDeliversOverSocket(t *testing.T) {
	// macOS caps Unix socket paths at 104 bytes; t.TempDir() under /var/folders exceeds it.
	dir, err := os.MkdirTemp("/tmp", "am-peer")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer func() { _ = ln.Close() }()

	received := make(chan string, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		received <- line
	}()

	t.Setenv("AGENT_MSG_EVENT_LOG", filepath.Join(t.TempDir(), "events.jsonl"))
	res, err := Send(SendOptions{
		Target:    "Orchestration",
		Message:   "hello desktop",
		Raw:       true,
		Timeout:   5 * time.Second,
		Transport: TransportAuto,
		PeerSession: &session.Session{
			PID:                 os.Getpid(),
			SessionID:           "desktop-uuid",
			Name:                "Orchestration",
			Entrypoint:          "claude-desktop",
			Status:              session.StatusIdle,
			PeerProtocol:        1,
			MessagingSocketPath: sockPath,
		},
	})
	if err != nil {
		t.Fatalf("Send to peer-only session failed: %v", err)
	}
	if res.Transport != TransportPeer {
		t.Errorf("Transport = %q, want %q", res.Transport, TransportPeer)
	}
	select {
	case frame := <-received:
		if !strings.Contains(frame, "hello desktop") {
			t.Errorf("socket received %q, want message body", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for peer frame on socket")
	}
}

func TestPeerOnlySessionRefusesTmuxTransportAndSlashCommands(t *testing.T) {
	desktop := &session.Session{
		PID:                 os.Getpid(),
		Status:              session.StatusIdle,
		PeerProtocol:        1,
		MessagingSocketPath: "/tmp/nonexistent-desktop.sock",
	}

	for _, opts := range []SendOptions{
		{Target: "Orchestration", Message: "hi", Transport: TransportTmux, PeerSession: desktop},
		{Target: "Orchestration", Message: "/compact", Transport: TransportAuto, PeerSession: desktop},
		{Target: "Orchestration", Message: "hi", Transport: TransportAuto, PeerSession: desktop},
	} {
		sc := &sendContext{opts: opts, result: &SendResult{}}
		done, err := sc.trySendPeer()
		if !done || err == nil {
			t.Errorf("opts=%+v: got done=%v err=%v, want settled error without tmux fallback", opts, done, err)
		}
	}
}

// Outside tmux ($TMUX_PANE and $TMUX unset), resolveSender must identify an enclosing
// Claude session (such as Claude Desktop) and must never ask tmux for the focused pane.
func TestResolveSenderOutsideTmuxPrefersAncestorSessionAndNeverBorrowsFocusedPane(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX", "")

	exec := &recordingExecutor{}
	prev := tmux.DefaultExecutor
	tmux.DefaultExecutor = exec
	t.Cleanup(func() { tmux.DefaultExecutor = prev })

	store := writeRegistry(t, map[string]any{
		"name":       "Orchestration",
		"entrypoint": "claude-desktop",
		"status":     "idle",
	})
	sc := &sendContext{sessions: store}
	if got := sc.resolveSender(); got != "Orchestration" {
		t.Errorf("resolveSender() = %q, want %q", got, "Orchestration")
	}
	if len(exec.calls) != 0 {
		t.Errorf("expected zero tmux calls outside tmux, got %v", exec.calls)
	}

	// With no enclosing Claude session and no tmux env, fall back to "unknown" rather
	// than asking tmux for whichever pane happens to be focused.
	scEmpty := &sendContext{sessions: session.NewStore(t.TempDir())}
	if got := scEmpty.resolveSender(); got != "unknown" {
		t.Errorf("resolveSender() with no session = %q, want %q", got, "unknown")
	}
	if len(exec.calls) != 0 {
		t.Errorf("expected zero tmux calls when outside tmux, got %v", exec.calls)
	}
}
