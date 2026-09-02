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

// Between focusing an option and selecting it, a human at the pane can press an arrow key.
// The fingerprint deliberately ignores the cursor, so nothing else in the pipeline would
// notice — and Enter would then select their option under this tool's name.
func TestACursorMovedByAHumanBeforeEnterSelectsNothing(t *testing.T) {
	moved := strings.NewReplacer(
		"❯ 2. Write-behind cache", "  2. Write-behind cache",
		"  3. No cache", "❯ 3. No cache",
	).Replace(pickerFocused)
	if moved == pickerFocused {
		t.Fatal("fixture did not change: the cursor markers are not where this test expects")
	}

	pane := &fakePane{frames: []string{pickerFocused, pickerFocused, pickerFocused, moved}}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() succeeded after the cursor moved off the matched option")
	}
	if !strings.Contains(err.Error(), "moved off") {
		t.Errorf("error %q does not name the rule that fired", err)
	}
	if pane.pressed(tmux.KeyEnter) {
		t.Fatal("Enter was pressed with the cursor on an option nobody chose")
	}
}

// The same question asked twice leaves the first answer in the visible scrollback. A
// verification that tests for the label's presence reads that one and confirms a selection
// this relay never made.
func TestAnOldAnswerInScrollbackDoesNotConfirmThisOne(t *testing.T) {
	const stale = "  ⎿  → Write-behind cache\n"
	picker := strings.Replace(pickerFocused, "  Nothing else.\n", "  Nothing else.\n"+stale, 1)
	closed := strings.Replace(idleAfterAnswer, "  Ran 1 shell command\n", stale, 1)
	if picker == pickerFocused || closed == idleAfterAnswer {
		t.Fatal("fixtures did not change: the stale answer was never planted")
	}

	pane := &fakePane{frames: []string{picker, picker, picker, picker, closed}}
	stubPane(t, pane)

	_, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 30 * time.Second,
	})
	if err == nil {
		t.Fatal("Answer() reported success off an answer that was already on screen " +
			"before it pressed anything")
	}
	if !strings.Contains(err.Error(), "unconfirmed") {
		t.Errorf("error %q does not tell the caller what landed is unconfirmed", err)
	}
}

// A picker found with its note editor open and empty. The field is not blank in that
// state — it shows prose Claude Code writes per question ("Add notes on this design…") —
// so a relay that reported whatever the field held would tell its caller it had cleared
// away someone's words when it had cleared nothing.
//
// The distinction is made by pressing rather than by reading: C-u moves real text and
// cannot move a placeholder.
func TestAnEmptyNoteFieldIsNotReportedAsClearedText(t *testing.T) {
	pane := &fakePane{frames: []string{pickerNoteEditorOpen}}
	stubPane(t, pane)

	result, err := Answer(Options{
		Target:  "test:0.0",
		Option:  "Write-behind cache",
		Timeout: 20 * time.Second,
	})
	// Whether this run reaches a confirmed answer is not the point — the fake pane never
	// closes the picker. What must hold either way is that the placeholder was not
	// reported as somebody's note.
	if result != nil && result.ClearedNote != "" {
		t.Errorf("ClearedNote = %q; the field was empty and showed only its placeholder",
			result.ClearedNote)
	}
	if err == nil && result == nil {
		t.Fatal("Answer returned neither a result nor an error")
	}
}
