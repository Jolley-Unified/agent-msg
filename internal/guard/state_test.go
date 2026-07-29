package guard

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The state file is the guard's entire memory between turns, and nothing read back what
// SaveState wrote. Swapping the two fields in the format string left the whole repo green
// while producing the incident itself: the percentage parses as an epoch, LastFired lands
// in 1970, every window has "lapsed", and the guard asks again on every single turn.
func TestStateRoundTrips(t *testing.T) {
	path := StatePath(t.TempDir(), "sess")
	fired := time.Unix(1785178012, 0)

	if err := SaveState(path, State{LastFired: fired, Pct: 44}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	got := LoadState(path)
	if !got.LastFired.Equal(fired) {
		t.Errorf("LastFired = %v, want %v", got.LastFired, fired)
	}
	if got.Pct != 44 {
		t.Errorf("Pct = %d, want 44 — the fields are the wrong way round", got.Pct)
	}
}

// A damaged state file must re-arm the guard, never disable it. The failure direction
// matters: a truncated write that read as "recently fired" would suppress the handoff
// request silently and forever.
func TestLoadStateOnDamagedFilesReArmsTheGuard(t *testing.T) {
	for _, body := range []string{"", "   \n", "not-a-number 44", "0 44", "-1 44", "\x00\x00"} {
		path := filepath.Join(t.TempDir(), "s.guard")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadState(path); !got.LastFired.IsZero() {
			t.Errorf("%q yielded LastFired=%v; a damaged file must not suppress the guard", body, got.LastFired)
		}
	}
}

func TestLoadStateOnAMissingFileIsZero(t *testing.T) {
	if got := LoadState(filepath.Join(t.TempDir(), "absent.guard")); !got.LastFired.IsZero() {
		t.Errorf("LoadState on a missing file = %v, want zero", got.LastFired)
	}
}

// An empty handoff is the agent creating the file and dying before writing it. Counting
// that as compliance suppresses the guard for the whole compliance window on evidence of
// nothing at all.
func TestHandoffWrittenIgnoresAnEmptyDocument(t *testing.T) {
	dir := t.TempDir()
	path := HandoffPath(dir, "sess")

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !HandoffWritten(path).IsZero() {
		t.Error("an empty handoff counted as compliance")
	}

	if err := os.WriteFile(path, []byte("a real handoff"), 0o600); err != nil {
		t.Fatal(err)
	}
	if HandoffWritten(path).IsZero() {
		t.Error("a written handoff did not count")
	}
}

func TestHandoffWrittenOnAMissingFileIsZero(t *testing.T) {
	if !HandoffWritten(filepath.Join(t.TempDir(), "none.md")).IsZero() {
		t.Error("a handoff that does not exist reported a write time")
	}
}
