package answerer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// fakePane stands in for a tmux pane: it answers captures from a script of frames and
// records every key sent to it.
//
// Recording the keys is the point. "The note failed, so nothing was selected" is a claim
// about a keystroke that must not have happened, and no amount of reading the pane
// afterwards proves a key was never pressed — only watching the wire does.
type fakePane struct {
	mu     sync.Mutex
	frames []string // consumed one per capture; the last repeats
	keys   []string
	// swallowText drops literal text instead of appending it to the frame, standing in
	// for a note that does not reach the field.
	swallowText bool
	typed       string
}

func (f *fakePane) Run(args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch args[0] {
	case "capture-pane":
		frame := f.frames[0]
		if len(f.frames) > 1 {
			f.frames = f.frames[1:]
		}
		return frame, nil
	case "display-message":
		return strconv.Itoa(os.Getpid()), nil
	case "send-keys":
		if args[3] == "-l" {
			if !f.swallowText {
				f.typed += args[4]
			}
			return "", nil
		}
		f.keys = append(f.keys, args[3])
		return "", nil
	}
	return "", nil
}

func (f *fakePane) pressed(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range f.keys {
		if k == key {
			return true
		}
	}
	return false
}

// stubPane installs a fake pane and a registry entry saying the session is waiting on an
// AskUserQuestion picker, so a test reaches the keystroke sequence.
func stubPane(t *testing.T, pane *fakePane) {
	t.Helper()

	dir := t.TempDir()
	entry := map[string]any{
		"pid":        os.Getpid(),
		"sessionId":  "test-session",
		"status":     "waiting",
		"waitingFor": "input needed",
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal registry entry: %v", err)
	}
	path := filepath.Join(dir, strconv.Itoa(os.Getpid())+".json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write registry entry: %v", err)
	}

	prevDir, prevExec := sessionDir, tmux.DefaultExecutor
	sessionDir, tmux.DefaultExecutor = dir, pane
	t.Setenv("AGENT_MSG_EVENT_LOG", filepath.Join(dir, "events.jsonl"))
	t.Cleanup(func() { sessionDir, tmux.DefaultExecutor = prevDir, prevExec })
}

// A note that cannot be delivered must abort the whole answer. Selecting the option
// anyway would deliver a decision the human did not make: they chose that option *given*
// the note, and the note is often what redefines it.
func TestNoteThatNeverLandsSelectsNothing(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused, pickerNoteEditorOpen}, swallowText: true}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Note:    "only if the queue is durable",
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() succeeded with a note that never reached the field")
	}
	if !strings.Contains(err.Error(), "nothing was selected") {
		t.Errorf("error %q does not tell the caller nothing was selected", err)
	}
	if pane.pressed(tmux.KeyEnter) {
		t.Fatal("Enter was pressed after the note failed — the option was selected " +
			"without the note that qualified it")
	}
	if outcomeOf(err) != OutcomeAborted {
		t.Errorf("outcome = %q, want %q", outcomeOf(err), OutcomeAborted)
	}
}

// The failure path must hand the modal back the way it found it. A stranger's half-typed
// sentence sitting in the note field is words the human did not write, on a decision they
// are about to make.
func TestAFailedNoteIsClearedFromTheField(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused, pickerNoteEditorOpen}, swallowText: true}
	stubPane(t, pane)

	_, _ = Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Note:    "only if the queue is durable",
		Timeout: 10 * time.Second,
	})
	if !pane.pressed(tmux.KeyClearLine) {
		t.Error("the note field was never cleared after the note failed")
	}
}

// A modal that changed between the read and the keystroke is answering a different
// question than the one that was read. Observed live: a picker's content changed between
// two reads seconds apart.
func TestAPickerThatChangedMidAnswerSelectsNothing(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused, pickerDifferentQuestion}}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() succeeded against a picker that changed between reads")
	}
	if !strings.Contains(err.Error(), "changed between reads") {
		t.Errorf("error %q does not name the rule that fired", err)
	}
	if pane.pressed(tmux.KeyEnter) {
		t.Fatal("Enter was pressed at a picker that had changed underneath the read")
	}
}

// A picker that closed under us — cancelled at the pane, or advanced on its own — must
// not be pressed at. Enter would land on whatever replaced it.
func TestAPickerThatVanishedMidAnswerSelectsNothing(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused, idleAfterAnswer}}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() succeeded against a picker that had closed")
	}
	if pane.pressed(tmux.KeyEnter) {
		t.Fatal("Enter was pressed at a pane no longer showing the picker")
	}
}

// Escape at the option list cancels the picker, and a cancellation is itself an answer the
// session acts on. It may only ever be used to leave the note editor, never to back out
// of a relay.
func TestEscapeIsNeverUsedToBackOutOfAnAnswer(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused, pickerDifferentQuestion}}
	stubPane(t, pane)

	_, _ = Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 10 * time.Second,
	})
	if pane.pressed(tmux.KeyEscape) {
		t.Fatal("Escape was sent while the option list had focus — that cancels the " +
			"picker, which the session receives as an answer")
	}
}

// A relay that reported success without checking is only reporting that it sent
// keystrokes. The picker staying open means they did not take.
func TestAPickerStillOpenAfterEnterIsNotReportedAsAnswered(t *testing.T) {
	pane := &fakePane{frames: []string{pickerFocused}}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 3 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() reported success while the picker was still on screen")
	}
}
