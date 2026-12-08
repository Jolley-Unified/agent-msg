package tmux

import (
	"strings"
	"testing"
)

// twoPanes is a pane whose own process is Claude Code (pid 200) beside one whose
// process is a shell (pid 300), the shape tmux-resurrect leaves behind.
const twoPanes = "direct:0.0\tdirect\t0\t0\t120\t40\tclaude\t200\n" +
	"wrapped:0.0\twrapped\t0\t0\t120\t40\tzsh\t300"

func useProcesses(t *testing.T, table map[int]process) {
	t.Helper()
	original := readProcesses
	readProcesses = func() (map[int]process, error) { return table, nil }
	t.Cleanup(func() { readProcesses = original })
}

func TestPaneForPIDMatchesThePanesOwnProcess(t *testing.T) {
	useMock(t, &MockExecutor{Response: twoPanes})
	useProcesses(t, map[int]process{200: {parent: 1, command: "claude"}})

	got, err := PaneForPID(200)
	if err != nil || got != "direct:0.0" {
		t.Fatalf("PaneForPID(200) = %q, %v; want direct:0.0", got, err)
	}
}

// A pane restored by claude-tmux-resume runs `zsh -c claude-tmux-resume …`, so the
// Claude Code pid is the pane process's child and never equals #{pane_pid}.
func TestPaneForPIDFindsTheShellThatStartedIt(t *testing.T) {
	useMock(t, &MockExecutor{Response: twoPanes})
	useProcesses(t, map[int]process{
		301: {parent: 300, command: "claude"},
		300: {parent: 1, command: "zsh"},
	})

	got, err := PaneForPID(301)
	if err != nil || got != "wrapped:0.0" {
		t.Fatalf("PaneForPID(301) = %q, %v; want wrapped:0.0", got, err)
	}
}

// A Claude Code started by the agent in another pane is not that pane's session:
// resolving it there would type into the parent conversation.
func TestPaneForPIDStopsAtAnotherClaude(t *testing.T) {
	useMock(t, &MockExecutor{Response: twoPanes})
	useProcesses(t, map[int]process{
		401: {parent: 400, command: "/Users/x/.local/bin/claude"},
		400: {parent: 200, command: "bash"},
		200: {parent: 1, command: "claude"},
	})

	got, err := PaneForPID(401)
	if err == nil {
		t.Fatalf("PaneForPID(401) = %q; want an error, it belongs to no pane", got)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error %q does not name the pid", err)
	}
}

// A headless agy process started by an agy pane (for example via launch-agent)
// belongs to no pane and must not resolve to its parent agy pane.
func TestPaneForPIDStopsAtAnotherAgy(t *testing.T) {
	const agyPanes = "agy:0.0\tagy\t0\t0\t120\t40\tagy\t210"
	useMock(t, &MockExecutor{Response: agyPanes})
	useProcesses(t, map[int]process{
		411: {parent: 410, command: "/usr/local/bin/agy"},
		410: {parent: 210, command: "zsh"},
		210: {parent: 1, command: "agy"},
	})

	if got, err := PaneForPID(411); err == nil {
		t.Fatalf("PaneForPID(411) = %q; want an error, it belongs to no pane", got)
	}
}

func TestPaneForPIDWithNoPaneAncestor(t *testing.T) {
	useMock(t, &MockExecutor{Response: twoPanes})
	useProcesses(t, map[int]process{
		501: {parent: 500, command: "claude"},
		500: {parent: 1, command: "launchd-child"},
	})

	if got, err := PaneForPID(501); err == nil {
		t.Fatalf("PaneForPID(501) = %q; want an error", got)
	}
}

func TestParseProcessTable(t *testing.T) {
	table := parseProcessTable("  1     0 /sbin/launchd\n60566 60563 claude\n60563  1005 zsh\nbogus\n")
	want := process{parent: 60563, command: "claude"}
	if table[60566] != want {
		t.Errorf("table[60566] = %+v, want %+v", table[60566], want)
	}
	if table[1].command != "/sbin/launchd" {
		t.Errorf("table[1].command = %q", table[1].command)
	}
	if len(table) != 3 {
		t.Errorf("parsed %d rows, want 3", len(table))
	}
}
