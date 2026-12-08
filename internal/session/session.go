// Package session reads Claude Code's native session registry.
//
// Claude Code writes one JSON file per running process to ~/.claude/sessions/<pid>.json
// and updates it reactively whenever the session's status changes. That registry is the
// authoritative answer to "is this agent busy?" — strictly better than inferring it from
// rendered terminal output, because a busy session does not always render a spinner.
//
// It is not, however, sufficient on its own: some modal dialogs (notably Rewind) leave
// the status at "idle" while the TUI is unable to accept input. Callers must treat this
// package as one of two signals, alongside the profile scrape.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// Status is the lifecycle state Claude Code reports for a session.
//
// Derived by Claude Code as: any pending dialog yields StatusWaiting (with WaitingFor
// naming the dialog); otherwise loading or delegated work yields StatusBusy; otherwise
// StatusIdle. StatusShell substitutes for StatusIdle when the session sits in shell mode.
type Status string

const (
	StatusBusy    Status = "busy"
	StatusIdle    Status = "idle"
	StatusWaiting Status = "waiting"
	StatusShell   Status = "shell"
)

// Errors returned by Store lookups.
var (
	// ErrNoSession means no registry file exists for the pid. A pane can run claude
	// and still have no file — sessions blocked in a startup dialog have not written
	// one yet. Callers must treat this as unknown, never as idle.
	ErrNoSession = errors.New("no session registry entry")

	// ErrDeadSession means a registry file exists but its process is gone. Claude Code
	// reaps these lazily, so stale files claiming "busy" outlive their process.
	ErrDeadSession = errors.New("session process is not running")
)

// Session is one entry in the registry.
type Session struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"sessionId"`
	CWD             string `json:"cwd"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	Kind            string `json:"kind"`
	Entrypoint      string `json:"entrypoint"`
	Status          Status `json:"status"`
	WaitingFor      string `json:"waitingFor"`
	StartedAt       int64  `json:"startedAt"`
	UpdatedAt       int64  `json:"updatedAt"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`

	// Peer messaging: the session's own listener, and the frame version it speaks.
	PeerProtocol        int    `json:"peerProtocol"`
	MessagingSocketPath string `json:"messagingSocketPath"`
}

// Peerable reports whether this session will accept a protocol-1 peer frame.
//
// Exact version match: a later protocol may change the frame shape, and a v1 frame sent
// at it fails in whatever way that change happens to produce.
func (s *Session) Peerable() bool {
	return s.PeerProtocol == 1 && s.MessagingSocketPath != ""
}

// Ready reports whether the session will accept an injected message.
//
// Only StatusIdle qualifies. StatusShell is excluded deliberately: keystrokes there go to
// a shell rather than the agent's prompt. Every StatusWaiting value — "input needed",
// "permission prompt", "dialog open", "sandbox request", "worker request" — means a dialog
// owns the keyboard, where injecting would answer a question meant for a human.
func (s *Session) Ready() bool {
	return s.Status == StatusIdle
}

// Blocked reports whether a dialog is waiting on human input.
func (s *Session) Blocked() bool {
	return s.Status == StatusWaiting
}

// Describe renders the session state for CLI output and error messages.
func (s *Session) Describe() string {
	if s.WaitingFor != "" {
		return fmt.Sprintf("%s (%s)", s.Status, s.WaitingFor)
	}
	return string(s.Status)
}

// Store reads session registry files from a directory.
type Store struct {
	dir string
	// alive reports whether a pid has a running process. Overridable in tests.
	alive func(pid int) bool
}

// DefaultDir returns Claude Code's session registry directory, honoring
// CLAUDE_CONFIG_DIR when set.
func DefaultDir() string {
	if cfg := os.Getenv("CLAUDE_CONFIG_DIR"); cfg != "" {
		return filepath.Join(cfg, "sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".claude/sessions"
	}
	return filepath.Join(home, ".claude", "sessions")
}

// NewStore returns a Store reading from dir. An empty dir means DefaultDir.
func NewStore(dir string) *Store {
	if dir == "" {
		dir = DefaultDir()
	}
	return &Store{dir: dir, alive: Alive}
}

// sessionFilePattern matches the registry's <pid>.json naming, mirroring the same
// check Claude Code applies when it scans the directory.
var sessionFilePattern = regexp.MustCompile(`^\d+\.json$`)

// ByPID returns the session for a pid.
//
// Liveness is checked against the process table rather than the file's timestamps:
// Claude Code itself reaps stale entries by pid liveness, and a wedged session can go
// a long time without touching its file while remaining perfectly alive.
func (s *Store) ByPID(pid int) (*Session, error) {
	path := filepath.Join(s.dir, strconv.Itoa(pid)+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("read session %d: %w", pid, err)
	}

	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, fmt.Errorf("parse session %d: %w", pid, err)
	}
	if !s.alive(sess.PID) {
		return nil, ErrDeadSession
	}
	return &sess, nil
}

// All returns every live session in the registry, skipping dead and unparseable entries.
func (s *Store) All() ([]*Session, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read session dir: %w", err)
	}

	var sessions []*Session
	for _, entry := range entries {
		if entry.IsDir() || !sessionFilePattern.MatchString(entry.Name()) {
			continue
		}
		pid, err := strconv.Atoi(entry.Name()[:len(entry.Name())-len(".json")])
		if err != nil {
			continue
		}
		sess, err := s.ByPID(pid)
		if err != nil {
			continue // dead, vanished, or malformed — not this function's problem
		}
		sessions = append(sessions, sess)
	}
	return sessions, nil
}

// Alive reports whether a process exists. Signal 0 performs the permission and
// existence checks without delivering anything.
//
// Exported because sidecar resolution asks the same question, and two liveness checks
// that could disagree is worse than one shared answer.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	// EPERM means the process exists but belongs to another user — still alive.
	return err == nil || errors.Is(err, syscall.EPERM)
}
