package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// State is what one session's guard remembers between turns.
//
// Deliberately small. The previous version kept a fire count, and the count was the bug:
// it made "asked three times" a reason to stop asking, which disarms exactly the session
// that is taking a while to comply. All that needs remembering is when the last ask
// happened; whether the request is still outstanding is derived from the handoff.
type State struct {
	LastFired time.Time
	Pct       int
}

// StatePath names the state file for a session.
func StatePath(dir, sessionID string) string {
	return filepath.Join(dir, sessionID+".guard")
}

// LoadState reads a session's state. A missing, empty, or unparseable file means no state
// — which re-arms the guard rather than disabling it, because a truncated write must not
// be able to switch the loop off silently.
func LoadState(path string) State {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return State{}
	}
	epoch, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || epoch <= 0 {
		return State{}
	}
	state := State{LastFired: time.Unix(epoch, 0)}
	if len(fields) > 1 {
		state.Pct, _ = strconv.Atoi(fields[1])
	}
	return state
}

// SaveState records an ask. The format stays whitespace-separated text so the file is
// still readable with cat, and still removable by the PostCompact hook, which is what
// ends a cycle.
func SaveState(path string, state State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	line := fmt.Sprintf("%d %d\n", state.LastFired.Unix(), state.Pct)
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		return fmt.Errorf("write guard state: %w", err)
	}
	return nil
}

// HandoffPath names a session's handoff document.
func HandoffPath(dir, sessionID string) string {
	return filepath.Join(dir, sessionID+".md")
}

// HandoffWritten returns when the handoff was last written, or the zero time when there
// is none. An empty file does not count: the agent creating it and dying before writing
// is not evidence of compliance.
func HandoffWritten(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return time.Time{}
	}
	return info.ModTime()
}
