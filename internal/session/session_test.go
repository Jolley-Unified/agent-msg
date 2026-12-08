package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// newTestStore builds a Store over a temp registry directory with a scripted liveness
// oracle, so tests can describe dead processes without spawning any.
func newTestStore(t *testing.T, live map[int]bool) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s := NewStore(dir)
	s.alive = func(pid int) bool { return live[pid] }
	return s, dir
}

func writeSession(t *testing.T, dir string, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture %s: %v", name, err)
	}
}

// Verbatim registry entries from ~/.claude/sessions, captured 2026-07-27 (2.1.220).
const (
	busyEntry = `{"pid":5041,"sessionId":"1a113cbf-7671-4fa6-a779-cca91afa6ede",
	"cwd":"/Users/joshuajolley/dev/firenote","startedAt":1785169772410,
	"version":"2.1.220","kind":"interactive","entrypoint":"cli",
	"name":"mc-unopenable-claims-issue/01-spiral-102208","updatedAt":1785178012062,
	"status":"busy","statusUpdatedAt":1785178012062}`

	idleEntry = `{"pid":37163,"sessionId":"e636a083-0d4f-4da9-abca-007bc422525f",
	"cwd":"/tmp/am-probe","startedAt":1785182586461,"version":"2.1.220",
	"kind":"interactive","entrypoint":"cli","name":"am-probe-63","nameSource":"derived",
	"status":"idle","updatedAt":1785182586575,"statusUpdatedAt":1785182586575}`

	waitingEntry = `{"pid":45244,"sessionId":"c0ffee00-0000-4000-8000-000000000000",
	"cwd":"/Users/joshuajolley/dev/firenote","startedAt":1785169772410,
	"version":"2.1.220","kind":"interactive","entrypoint":"cli",
	"name":"mc-payer-mismatch-bug/01-spiral-102214","updatedAt":1785178012062,
	"status":"waiting","waitingFor":"input needed","statusUpdatedAt":1785178012062}`

	permissionEntry = `{"pid":9001,"sessionId":"d0d0d0d0-0000-4000-8000-000000000000",
	"cwd":"/tmp","status":"waiting","waitingFor":"permission prompt",
	"version":"2.1.220","kind":"interactive"}`
)

func TestByPIDReadsStatus(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: true, 37163: true, 45244: true})
	writeSession(t, dir, "5041.json", busyEntry)
	writeSession(t, dir, "37163.json", idleEntry)
	writeSession(t, dir, "45244.json", waitingEntry)

	tests := []struct {
		pid        int
		wantStatus Status
		wantWait   string
		wantReady  bool
	}{
		{5041, StatusBusy, "", false},
		{37163, StatusIdle, "", true},
		{45244, StatusWaiting, "input needed", false},
	}
	for _, tt := range tests {
		sess, err := store.ByPID(tt.pid)
		if err != nil {
			t.Fatalf("ByPID(%d): %v", tt.pid, err)
		}
		if sess.Status != tt.wantStatus {
			t.Errorf("pid %d status = %q, want %q", tt.pid, sess.Status, tt.wantStatus)
		}
		if sess.WaitingFor != tt.wantWait {
			t.Errorf("pid %d waitingFor = %q, want %q", tt.pid, sess.WaitingFor, tt.wantWait)
		}
		if sess.Ready() != tt.wantReady {
			t.Errorf("pid %d Ready() = %v, want %v", tt.pid, sess.Ready(), tt.wantReady)
		}
	}
}

// TestOnlyIdleIsReady is the safety contract at the registry layer. Every "waiting"
// variant means a dialog holds the keyboard, and a message injected there gets consumed
// as the answer to whatever was asked.
func TestOnlyIdleIsReady(t *testing.T) {
	cases := []struct {
		status Status
		ready  bool
	}{
		{StatusIdle, true},
		{StatusBusy, false},
		{StatusWaiting, false},
		{StatusShell, false},
		{Status("something-new"), false},
	}
	for _, tt := range cases {
		s := &Session{Status: tt.status}
		if s.Ready() != tt.ready {
			t.Errorf("status %q Ready() = %v, want %v", tt.status, s.Ready(), tt.ready)
		}
	}
}

// TestMissingEntryIsNotIdle covers the startup-dialog case: a pane can be running claude
// before any registry file exists. Reporting that as idle would inject into a session
// sitting on a first-run prompt.
func TestMissingEntryIsNotIdle(t *testing.T) {
	store, _ := newTestStore(t, map[int]bool{})
	_, err := store.ByPID(4242)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("ByPID for absent entry = %v, want ErrNoSession", err)
	}
}

// TestDeadProcessIsRejected covers stale files. Claude Code reaps these lazily, so an
// entry claiming "busy" can outlive its process and block a reused pane forever.
func TestDeadProcessIsRejected(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: false})
	writeSession(t, dir, "5041.json", busyEntry)

	if _, err := store.ByPID(5041); !errors.Is(err, ErrDeadSession) {
		t.Fatalf("ByPID for dead process = %v, want ErrDeadSession", err)
	}
}

func TestAllSkipsDeadAndMalformed(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: true, 37163: false, 45244: true})
	writeSession(t, dir, "5041.json", busyEntry)
	writeSession(t, dir, "37163.json", idleEntry) // process is dead
	writeSession(t, dir, "45244.json", waitingEntry)
	writeSession(t, dir, "8888.json", "{not json")
	writeSession(t, dir, "notes.txt", "ignored")
	writeSession(t, dir, "abc.json", "{}") // non-numeric name

	sessions, err := store.All()
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	if len(sessions) != 2 {
		names := make([]string, len(sessions))
		for i, s := range sessions {
			names[i] = s.Name
		}
		t.Fatalf("All returned %d sessions (%v), want 2", len(sessions), names)
	}
}

func TestAllOnMissingDir(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "does-not-exist"))
	sessions, err := store.All()
	if err != nil {
		t.Fatalf("All on missing dir = %v, want nil error", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("All on missing dir returned %d sessions, want 0", len(sessions))
	}
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		sess Session
		want string
	}{
		{Session{Status: StatusIdle}, "idle"},
		{Session{Status: StatusBusy}, "busy"},
		{Session{Status: StatusWaiting, WaitingFor: "permission prompt"}, "waiting (permission prompt)"},
	}
	for _, tt := range tests {
		if got := tt.sess.Describe(); got != tt.want {
			t.Errorf("Describe() = %q, want %q", got, tt.want)
		}
	}
}

func TestBlocked(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{9001: true})
	writeSession(t, dir, "9001.json", permissionEntry)

	sess, err := store.ByPID(9001)
	if err != nil {
		t.Fatalf("ByPID: %v", err)
	}
	if !sess.Blocked() {
		t.Error("permission prompt should report Blocked()")
	}
	if sess.Ready() {
		t.Error("permission prompt must never report Ready()")
	}
}

// TestForProcessDirectHit is the common case: tmux reports claude's own pid as pane_pid,
// so no process walk is needed.
func TestForProcessDirectHit(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{37163: true})
	writeSession(t, dir, "37163.json", idleEntry)

	sess, err := store.ForProcess(37163)
	if err != nil {
		t.Fatalf("ForProcess: %v", err)
	}
	if sess.PID != 37163 {
		t.Errorf("ForProcess returned pid %d, want 37163", sess.PID)
	}
}

// TestForProcessDeadEntryStopsSearch pins that a dead entry for the requested pid is a
// final answer. Falling through to a descendant search could otherwise attach an
// unrelated session to the pane.
func TestForProcessDeadEntryStopsSearch(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: false})
	writeSession(t, dir, "5041.json", busyEntry)

	if _, err := store.ForProcess(5041); !errors.Is(err, ErrDeadSession) {
		t.Fatalf("ForProcess with dead entry = %v, want ErrDeadSession", err)
	}
}

// BySessionID is what lets the hooks stop holding pids. It is also why a resume can no
// longer land in a foreign pane: the session id is the lookup key, so there is no
// after-the-fact validation to forget — an id that does not name a live session simply
// does not resolve.
func TestBySessionIDFindsTheLiveSession(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: true, 37163: true})
	writeSession(t, dir, "5041.json", busyEntry)
	writeSession(t, dir, "37163.json", idleEntry)

	sess, err := store.BySessionID("e636a083-0d4f-4da9-abca-007bc422525f")
	if err != nil {
		t.Fatalf("BySessionID: %v", err)
	}
	if sess.PID != 37163 {
		t.Errorf("resolved pid %d, want 37163", sess.PID)
	}

	// ...and the mirror. ReadDir sorts lexically and "37163" < "5041", so the lookup above
	// happens to want the first entry — which cannot tell "returns the session with this
	// id" apart from "returns the first live session". The sidecar package learned this
	// the hard way; the same fixture symmetry costs one extra lookup here.
	sess, err = store.BySessionID("1a113cbf-7671-4fa6-a779-cca91afa6ede")
	if err != nil {
		t.Fatalf("BySessionID: %v", err)
	}
	if sess.PID != 5041 {
		t.Errorf("resolved pid %d, want 5041 — listing order decided this, not the id", sess.PID)
	}
}

func TestBySessionIDRefusesAnUnknownID(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: true})
	writeSession(t, dir, "5041.json", busyEntry)

	if _, err := store.BySessionID("nobody-here"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("BySessionID for an unknown id = %v, want ErrNoSession", err)
	}
	if _, err := store.BySessionID(""); !errors.Is(err, ErrNoSession) {
		t.Fatalf("BySessionID(\"\") = %v, want ErrNoSession", err)
	}
}

// A session whose process has exited must not resolve, or the loop would address a pane
// that has moved on to something else entirely.
func TestBySessionIDIgnoresDeadSessions(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{5041: false})
	writeSession(t, dir, "5041.json", busyEntry)

	if _, err := store.BySessionID("1a113cbf-7671-4fa6-a779-cca91afa6ede"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("BySessionID for a dead session = %v, want ErrNoSession", err)
	}
}

func TestProcessAliveOnSelf(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Error("Alive reported the test process as dead")
	}
	if Alive(-1) {
		t.Error("Alive accepted a negative pid")
	}
}

func TestForAncestorFindsEnclosingSession(t *testing.T) {
	store, dir := newTestStore(t, map[int]bool{27764: true})
	writeSession(t, dir, "27764.json", `{"pid":27764,"sessionId":"s-orch","entrypoint":"claude-desktop","name":"Orchestration","status":"idle","peerProtocol":1,"messagingSocketPath":"/tmp/27764.sock"}`)

	orig := readProcessLinks
	readProcessLinks = func() (map[int][]int, map[int]int, error) {
		return nil, map[int]int{
			90002: 90001, // agent-msg -> bash
			90001: 27764, // bash -> claude-desktop session
			27764: 1,
		}, nil
	}
	t.Cleanup(func() { readProcessLinks = orig })

	sess, err := store.ForAncestor(90002)
	if err != nil {
		t.Fatalf("ForAncestor(90002): %v", err)
	}
	if sess.PID != 27764 || sess.Name != "Orchestration" {
		t.Errorf("got pid=%d name=%q, want 27764 Orchestration", sess.PID, sess.Name)
	}

	if _, err := store.ForAncestor(77777); !errors.Is(err, ErrNoSession) {
		t.Errorf("ForAncestor(77777) = %v, want ErrNoSession", err)
	}
}
