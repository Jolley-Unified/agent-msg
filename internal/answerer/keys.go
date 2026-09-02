package answerer

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/modal"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// logDest is where verbose output goes. A variable so tests can read it back.
var logDest = os.Stderr

const (
	// settleDelay lets the TUI repaint before the frame is read back. Every step here
	// reads the screen to decide the next one, so a read of the previous frame is a
	// wrong decision rather than a slow one.
	settleDelay = 250 * time.Millisecond

	// verifyAttempts and verifyInterval bound the wait for the answered transcript to
	// render after the modal closes.
	verifyAttempts = 20
	verifyInterval = 400 * time.Millisecond

	// noteClearAttempts bounds emptying the note field on the failure path. C-u clears
	// one rendered line, and the field wraps, so a long note needs one press per line.
	noteClearAttempts = 40
)

// keyNoteOpen is the picker's binding for the note field, read off its own footer.
const keyNoteOpen = "n"

// deliver drives the keystroke sequence that answers the picker.
//
// Ordered so the only irreversible keystroke is the last one. Moving the cursor, opening
// the note field, typing into it and closing it again are all recoverable; Enter on the
// option list is not. Everything that could fail therefore fails before it.
func (ac *answerContext) deliver() error {
	q, err := ac.confirmUnchanged()
	if err != nil {
		return err
	}
	if err := ac.clearForeignNote(q); err != nil {
		return err
	}
	if err := ac.focusTarget(); err != nil {
		return err
	}
	if ac.opts.Note != "" {
		if err := ac.attachNote(); err != nil {
			if residue := ac.abandonNote(); residue != "" {
				return fmt.Errorf("%w. %s", err, residue)
			}
			return err
		}
	}
	landed, err := ac.confirmReadyToCommit()
	if err != nil {
		return err
	}
	if err := ac.submit(); err != nil {
		return err
	}
	return ac.confirmLanded(landed)
}

// confirmReadyToCommit is the last look before the irreversible press, and the only one
// that also checks where the cursor is.
//
// The fingerprint deliberately ignores cursor position — this verb moves it itself — so
// nothing before this point would notice the cursor moving for any other reason. Several
// hundred milliseconds pass between focusing an option and selecting it, and a human at
// the real pane can spend them pressing an arrow key. Enter would then select whatever
// they moved to, under this tool's name.
//
// It also counts how many times the chosen label already appears as an answer in the
// visible scrollback, so the check afterwards looks for a new one rather than any one.
func (ac *answerContext) confirmReadyToCommit() (int, error) {
	q, capture, err := ac.reread()
	if err != nil {
		return 0, err
	}
	focused, ok := q.Focused()
	if !ok {
		return 0, abortedf("no option on %s shows the cursor any more; nothing was selected",
			ac.opts.Target)
	}
	if focused.Label != ac.target.Label {
		return 0, abortedf("the cursor on %s moved off %q before it could be selected "+
			"(it is on %q); nothing was selected",
			ac.opts.Target, ac.target.Label, focused.Label)
	}
	return ac.countAnswered(capture), nil
}

// reread re-parses the picker, insisting it is still the same one that was planned
// against.
//
// This is the optimistic-concurrency check, and it runs before every keystroke rather
// than once at the start. An AskUserQuestion modal has been observed changing content
// between two reads seconds apart; a stale read plus a blind keystroke answers a question
// nobody asked.
func (ac *answerContext) reread() (*modal.Question, string, error) {
	capture, err := ac.capture()
	if err != nil {
		return nil, "", err
	}
	if kind := modal.Classify(capture); kind != modal.DialogQuestion {
		return nil, "", abortedf("the question picker on %s is gone (now: %s); "+
			"nothing was selected", ac.opts.Target, kind)
	}
	q, err := modal.Parse(capture)
	if err != nil {
		return nil, "", abortedf("the picker on %s became unreadable mid-answer (%v); "+
			"nothing was selected", ac.opts.Target, err)
	}
	if q.Fingerprint() != ac.question.Fingerprint() {
		what := ac.question.Diff(q)
		if what == "" {
			what = "something outside the question text moved"
		}
		return nil, "", abortedf("the picker on %s changed between reads — %s; "+
			"nothing was selected. Re-read it and answer again", ac.opts.Target, what)
	}
	return q, capture, nil
}

// rereadPicker drops the frame, for the callers that only want the parsed picker.
func (ac *answerContext) rereadPicker() (*modal.Question, error) {
	q, _, err := ac.reread()
	return q, err
}

// confirmUnchanged re-reads to assert the modal is still the planned one, and hands back
// what it read so the next step does not read the same frame again.
func (ac *answerContext) confirmUnchanged() (*modal.Question, error) {
	q, _, err := ac.reread()
	return q, err
}

// focusTarget walks the cursor onto the matched option.
//
// One key per iteration with a re-read between, rather than a computed number of presses
// sent in a burst. The list clamps at both ends instead of wrapping, so a miscount is
// silent, and a burst gives the modal no chance to be checked for having moved
// underneath it.
func (ac *answerContext) focusTarget() error {
	budget := 2*len(ac.question.Options) + 4
	for step := 0; step < budget; step++ {
		q, err := ac.rereadPicker()
		if err != nil {
			return err
		}
		focused, ok := q.Focused()
		if !ok {
			return abortedf("no option on %s shows the cursor; nothing was selected", ac.opts.Target)
		}
		if focused.Label == ac.target.Label {
			logVerbose(ac.opts.Verbose, "cursor is on %q", focused.Label)
			return nil
		}
		key := tmux.KeyDown
		if focused.Index > ac.target.Index {
			key = tmux.KeyUp
		}
		if err := ac.press(key); err != nil {
			return err
		}
	}
	return abortedf("could not move the cursor onto %q on %s within %d keypresses; "+
		"nothing was selected", ac.target.Label, ac.opts.Target, budget)
}

// clearForeignNote empties a note field that was already open when this relay arrived, and
// records what it removed.
//
// A picker can be found mid-interaction: someone visited the pane, pressed n, and typed.
// That state has to be resolved before anything else, because every keystroke this verb
// sends means something different while the editor holds focus — n types an "n", Enter
// submits the note with no option selected, and the arrow keys move a text cursor rather
// than the option list.
//
// The text is cleared rather than kept, so the answer carries this relay's note or none.
// It is also reported: a note redefines the option it rides with, and words removed from a
// live decision should not vanish silently.
func (ac *answerContext) clearForeignNote(q *modal.Question) error {
	if !q.NoteEditorOpen {
		return nil
	}
	found := collapse(q.NoteText)

	// Stopping when a press changes nothing rather than when the field reads empty: an
	// empty field shows placeholder prose, not blank, and that wording is Claude Code's
	// to change.
	cleared := false
	for budget := noteClearAttempts; budget > 0; budget-- {
		before := q.NoteText
		if err := ac.press(tmux.KeyClearLine); err != nil {
			return err
		}
		next, stillOpen := ac.openNoteEditor()
		if !stillOpen {
			return nil
		}
		q = next
		if q.NoteText == before {
			break
		}
		cleared = true
	}

	// Whether anything was really there is answered by whether clearing changed it. An
	// open, empty field is not blank — it shows prose Claude Code writes per question —
	// so reporting whatever it held would name that placeholder as someone's words. C-u
	// moves real text and cannot move a placeholder, and needs no knowledge of either.
	if cleared {
		ac.result.ClearedNote = found
		logVerbose(ac.opts.Verbose, "cleared a note left in the field: %q", found)
	}
	if showing := noteSurvivor(q, found); showing != "" {
		return abortedf("could not clear the note already in the field on %s "+
			"(it still shows %q); answer this one at the pane; nothing was selected",
			ac.opts.Target, showing)
	}
	return ac.press(tmux.KeyEscape)
}

// noteSurvivor returns what the field is showing when any substantial word of want is
// still in it, and "" when none are.
//
// Measured against specific words rather than against emptiness, because the field is
// never empty — an empty one shows placeholder prose. Short words are skipped: they turn
// up inside the placeholder's own wording and would report a clean field as a dirty one.
func noteSurvivor(q *modal.Question, want string) string {
	showing := collapse(q.NoteText)
	for _, word := range strings.Fields(want) {
		if len(word) > 3 && strings.Contains(showing, word) {
			return showing
		}
	}
	return ""
}

// attachNote opens the note field, types the note, and closes the field again.
//
// Closing with Escape is the whole reason this sequence exists: Escape here keeps the
// note and hands focus back to the option list, where Enter selects. Enter pressed while
// the note field still has focus submits the note with NO option selected — a receiving
// session records that as "(notes only)", which is precisely the silently-different
// decision this verb must never deliver.
func (ac *answerContext) attachNote() error {
	if err := ac.press(keyNoteOpen); err != nil {
		return err
	}
	q, err := ac.rereadPicker()
	if err != nil {
		return err
	}
	if !q.NoteEditorOpen {
		return abortedf("the note field on %s did not open; nothing was selected", ac.opts.Target)
	}

	if err := ac.typeNote(); err != nil {
		return err
	}
	if err := ac.press(tmux.KeyEscape); err != nil {
		return err
	}

	q, err = ac.rereadPicker()
	if err != nil {
		return err
	}
	if q.NoteEditorOpen {
		return abortedf("the note field on %s did not close; nothing was selected", ac.opts.Target)
	}
	return ac.confirmNoteHeld(q)
}

// typeNote writes the note text and checks it reached the field.
func (ac *answerContext) typeNote() error {
	logVerbose(ac.opts.Verbose, "typing note (%d chars)", len(ac.opts.Note))
	if err := tmux.SendKeys(ac.opts.Target, ac.opts.Note, true); err != nil {
		return abortedf("could not type the note into %s (%v); nothing was selected", ac.opts.Target, err)
	}
	time.Sleep(settleDelay)

	q, err := ac.rereadPicker()
	if err != nil {
		return err
	}
	return ac.confirmNoteHeld(q)
}

// confirmNoteHeld checks the note field is showing the text that was asked for.
//
// A containment test rather than equality: the field renders its own placeholder prose
// when empty and the caller's text when not, and only the second is ours to assert on.
func (ac *answerContext) confirmNoteHeld(q *modal.Question) error {
	want := strings.Join(strings.Fields(ac.opts.Note), " ")
	got := strings.Join(strings.Fields(q.NoteText), " ")
	if !strings.Contains(got, want) {
		return abortedf("the note did not land in the field on %s — it shows %q, not %q; "+
			"nothing was selected. A long note can outrun what the field renders; "+
			"a shorter one will succeed", ac.opts.Target, got, want)
	}
	logVerbose(ac.opts.Verbose, "note is in the field")
	return nil
}

// abandonNote returns the picker to the state it was found in, after a note failed, and
// reports anything it could not clean up.
//
// A half-typed note left in the field is handed to whoever answers this modal by hand, as
// words they did not write on a decision they are about to make. So the field is emptied
// before the editor is closed. C-u clears one rendered line rather than the whole field,
// and the field wraps, so this loops on what the screen actually shows instead of
// pressing it once and assuming.
//
// Escape is sent only while the picker is still up: on a closed one it would land on an
// empty prompt, where Escape opens the rewind menu — trading a stray note for a wedged
// pane.
func (ac *answerContext) abandonNote() string {
	q, ok := ac.openNoteEditor()
	if !ok {
		return ""
	}
	logVerbose(ac.opts.Verbose, "clearing the partial note")

	// Stopping when a press changes nothing, rather than when the field reads empty: an
	// empty field is not blank, it shows placeholder prose Claude Code writes per
	// question, and treating that wording as the terminating condition would make this
	// loop depend on text that is free to change. "C-u removed nothing" needs no such
	// knowledge and cannot fail to terminate.
	for budget := noteClearAttempts; budget > 0; budget-- {
		before := q.NoteText
		if err := ac.press(tmux.KeyClearLine); err != nil {
			break
		}
		if q, ok = ac.openNoteEditor(); !ok {
			return ""
		}
		if q.NoteText == before {
			break
		}
	}

	if residue := ac.noteResidue(q); residue != "" {
		return residue
	}
	if err := ac.press(tmux.KeyEscape); err != nil {
		logVerbose(ac.opts.Verbose, "could not close the note editor: %v", err)
	}
	return ""
}

// noteResidue reports any of this relay's own text still showing in the note field.
//
// Measured against what was typed rather than against emptiness, because the field is
// never empty — it falls back to placeholder prose. Only our words left behind are a
// problem worth handing to the human.
func (ac *answerContext) noteResidue(q *modal.Question) string {
	showing := noteSurvivor(q, ac.opts.Note)
	if showing == "" {
		return ""
	}
	return fmt.Sprintf("Part of the note is still in the field on %s (%q); "+
		"clear it before answering", ac.opts.Target, showing)
}

// openNoteEditor re-reads the pane, reporting the picker only while its note editor still
// holds focus. Anything else — the picker gone, unreadable, or already back on the option
// list — means there is nothing left to clean up.
func (ac *answerContext) openNoteEditor() (*modal.Question, bool) {
	capture, err := ac.capture()
	if err != nil || modal.Classify(capture) != modal.DialogQuestion {
		logVerbose(ac.opts.Verbose, "picker is gone; leaving it alone")
		return nil, false
	}
	q, err := modal.Parse(capture)
	if err != nil || !q.NoteEditorOpen {
		return nil, false
	}
	return q, true
}

// submit presses the one key that answers.
func (ac *answerContext) submit() error {
	logVerbose(ac.opts.Verbose, "selecting %q", ac.target.Label)
	return ac.press(tmux.KeyEnter)
}

// confirmLanded proves from the screen that the picker closed on the expected option.
//
// "The keystrokes were sent" is a claim about this process; "the modal closed and the
// transcript names the option" is a fact about the target. Only the second is worth
// reporting to a caller who will act on it.
func (ac *answerContext) confirmLanded(before int) error {
	var lastKind modal.DialogKind
	for attempt := 0; attempt < verifyAttempts; attempt++ {
		time.Sleep(verifyInterval)
		capture, err := ac.capture()
		if err != nil {
			return err
		}
		lastKind = modal.Classify(capture)
		if lastKind == modal.DialogQuestion {
			// A multi-question picker does not close on a selection and writes
			// nothing to the transcript — it moves to its next question and waits
			// for Submit. So the observable is the picker having left the question
			// that was answered, not the picker being gone.
			if ac.question.Multi && ac.movedOff(capture) {
				logVerbose(ac.opts.Verbose, "confirmed: %q answered, picker moved on",
					ac.target.Label)
				return nil
			}
			continue
		}
		if ac.countAnswered(capture) > before {
			logVerbose(ac.opts.Verbose, "confirmed: the picker closed on %q", ac.target.Label)
			return nil
		}
		if strings.Contains(collapse(capture), "→ (notes only)") {
			return fmt.Errorf("%s recorded a notes-only answer: the note was delivered but "+
				"NO option was selected. Tell the session which option you meant", ac.opts.Target)
		}
	}
	if lastKind == modal.DialogQuestion {
		return fmt.Errorf("the picker on %s is still open after the keystrokes; "+
			"nothing was selected", ac.opts.Target)
	}
	return fmt.Errorf("the picker on %s closed but the transcript never showed it "+
		"answering with %q; what landed is unconfirmed", ac.opts.Target, ac.target.Label)
}

// movedOff reports the picker having left the question this relay answered.
//
// Read from the question on screen rather than from the tab bar: the bar renders every
// header at once and marks them by colour, which `capture-pane -p` does not carry. The
// prompt is unambiguous in plain text and it is the thing that changes when a selection
// lands on a multi-question picker.
func (ac *answerContext) movedOff(capture string) bool {
	q, err := modal.Parse(capture)
	if err != nil {
		return false
	}
	return q.Prompt != ac.question.Prompt
}

// countAnswered counts how many times the frame shows the chosen option as an answer.
//
// Counted rather than tested for presence: the same question can be asked twice in one
// session, and the earlier answer stays in the visible scrollback. Testing for presence
// would read that one and confirm a selection this relay never made.
func (ac *answerContext) countAnswered(capture string) int {
	return strings.Count(collapse(capture), "→ "+collapse(ac.target.Label))
}

// press sends one key and lets the TUI repaint.
func (ac *answerContext) press(key string) error {
	if err := ac.ctx.Err(); err != nil {
		return timedOutf("ran out of time answering %s; nothing was selected", ac.opts.Target)
	}
	if err := tmux.SendKey(ac.opts.Target, key); err != nil {
		return abortedf("could not send %s to %s (%v); nothing was selected", key, ac.opts.Target, err)
	}
	time.Sleep(settleDelay)
	return nil
}

// collapse normalises whitespace so a match survives the renderer's own padding.
func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
