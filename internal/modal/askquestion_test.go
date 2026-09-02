package modal

import (
	"strings"
	"testing"
)

// The dialog `answer` may act on is exactly one: a single-question AskUserQuestion picker.
// Every other frame has to reach a refusing caller, so classification is tested as the
// gate it is rather than as a labelling function.
func TestClassifyAnswerableOnlyForQuestionPicker(t *testing.T) {
	tests := []struct {
		name    string
		capture string
		want    DialogKind
	}{
		{"picker with notes", pickerWithNotes, DialogQuestion},
		{"picker with the note editor open", pickerNoteTyped, DialogQuestion},
		{"picker without notes", pickerWithoutNotes, DialogQuestion},
		{"multi-question picker", pickerMultiQuestion, DialogQuestion},
		{"approval gate", permissionPrompt, DialogPermission},
		{"no dialog at all", idlePane, DialogNone},
		{"a dialog this package does not know", modelPicker, DialogOther},
		{"empty capture", "", DialogNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.capture); got != tt.want {
				t.Errorf("Classify() = %s, want %s", got, tt.want)
			}
		})
	}
}

// Conversation prose must never be mistaken for a dialog. This is the failure this repo
// has already had twice through package profile: a regex over the whole capture matched
// an agent's own words and a pane spent days refusing sends over it. Classification here
// reads only the frame's last non-empty line, which a dialog owns and scrollback cannot
// reach, so prose quoting a footer verbatim still classifies as no dialog.
func TestClassifyIgnoresDialogWordingInConversation(t *testing.T) {
	prose := strings.Replace(idlePane,
		"  Ran 1 shell command",
		"  The footer reads: Enter to select · ↑/↓ to navigate · n to add notes · Esc to cancel\n"+
			"  and the gate asks Do you want to proceed?", 1)
	if prose == idlePane {
		t.Fatal("fixture no longer contains the line this test rewrites")
	}

	if got := Classify(prose); got != DialogNone {
		t.Errorf("Classify() = %s over conversation prose, want %s", got, DialogNone)
	}
}

func TestParseReadsTheQuestionAndItsChoices(t *testing.T) {
	q, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if q.Header != "Approach" {
		t.Errorf("Header = %q, want %q", q.Header, "Approach")
	}
	if q.Prompt != "Which cache approach?" {
		t.Errorf("Prompt = %q, want %q", q.Prompt, "Which cache approach?")
	}
	want := []string{"Write-through cache", "Write-behind cache", "No cache"}
	if got := q.Labels(); !equal(got, want) {
		t.Errorf("Labels() = %v, want %v", got, want)
	}
	if !q.NotesSupported {
		t.Error("NotesSupported = false; this picker's footer offers a note field")
	}
	if q.Multi {
		t.Error("Multi = true for a single-question picker")
	}
}

// The picker renders its own escape hatches inside the option list, and the layout without
// previews even numbers them alongside the real choices. Selecting one is not an answer to
// the question, so they must not be reachable.
func TestParseDropsThePickersOwnEscapeHatches(t *testing.T) {
	q, err := Parse(pickerWithoutNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	want := []string{"Deploy now", "Wait for review"}
	if got := q.Labels(); !equal(got, want) {
		t.Errorf("Labels() = %v, want %v", got, want)
	}
	if _, err := q.Match("Chat about this"); err == nil {
		t.Error("Match(\"Chat about this\") succeeded; a meta entry is not an answer")
	}
	if _, err := q.Match("Type something."); err == nil {
		t.Error("Match(\"Type something.\") succeeded; a meta entry is not an answer")
	}
}

// A picker whose options carry no previews has no note field. `answer` must be able to see
// that before it presses anything, because a note it cannot deliver has to abort the whole
// relay rather than fall back to a bare selection.
func TestParseReportsWhetherANoteCanBeAttached(t *testing.T) {
	withNotes, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	withoutNotes, err := Parse(pickerWithoutNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if !withNotes.NotesSupported {
		t.Error("a picker offering \"n to add notes\" reported NotesSupported = false")
	}
	if withoutNotes.NotesSupported {
		t.Error("a picker with no note field reported NotesSupported = true")
	}
}

// Enter means different things on either side of the note editor: on the option list it
// selects, and inside the editor it submits the note with NO option selected. Telling the
// two apart is what stops `answer` delivering a decision nobody made.
func TestParseSeesTheNoteEditorHoldingFocus(t *testing.T) {
	closed, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if closed.NoteEditorOpen {
		t.Error("NoteEditorOpen = true on a picker showing its resting note hint")
	}
	if closed.NoteText != "" {
		t.Errorf("NoteText = %q, want empty when no note is set", closed.NoteText)
	}

	open, err := Parse(pickerNoteTyped)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if !open.NoteEditorOpen {
		t.Error("NoteEditorOpen = false while the editor holds focus")
	}
	if !strings.Contains(open.NoteText, "only if the queue is durable") {
		t.Errorf("NoteText = %q, want the typed note", open.NoteText)
	}
}

func TestParseFindsTheCursor(t *testing.T) {
	q, err := Parse(pickerNoteTyped)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	focused, ok := q.Focused()
	if !ok {
		t.Fatal("Focused() found no cursor")
	}
	if focused.Label != "Write-behind cache" {
		t.Errorf("Focused() = %q, want %q", focused.Label, "Write-behind cache")
	}
}

// A call carrying several questions is answered one question at a time, so the tab bar has
// to be readable: which questions there are, and which of them are still open.
//
// This fixture's bar is "☐ Scope  ☐ Reviewer  ☐ Submit  ✔ Submit". The third question is
// genuinely *named* Submit — the prompt that produced it asked for a question by that name
// — and the trailing "✔ Submit" is the commit button, which carries a ✔ from the start.
// Reading the button as a fourth question would make this picker look permanently
// one-answer-short of complete.
func TestParseReadsEveryQuestionOnTheTabBarAndNotTheSubmitButton(t *testing.T) {
	q, err := Parse(pickerMultiQuestion)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if !q.Multi {
		t.Fatal("Multi = false for a call rendering a tab bar")
	}

	want := []string{"Scope", "Reviewer", "Submit"}
	if len(q.Tabs) != len(want) {
		t.Fatalf("read %d tabs %v, want %d — the ✔ Submit button is not a question", len(q.Tabs), q.Tabs, len(want))
	}
	for i, header := range want {
		if q.Tabs[i].Header != header {
			t.Errorf("tab %d = %q, want %q", i, q.Tabs[i].Header, header)
		}
		if q.Tabs[i].Answered {
			t.Errorf("tab %q reads as answered; every question on this bar carries ☐", header)
		}
	}
}

func TestMatchResolvesLabelsAndRefusesAnythingAmbiguous(t *testing.T) {
	q, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	tests := []struct {
		name    string
		want    string
		label   string
		wantErr bool
	}{
		{"exact", "No cache", "No cache", false},
		{"differing case", "no CACHE", "No cache", false},
		{"padded and wrapped", "  Write-behind   cache ", "Write-behind cache", false},
		{"unique prefix", "Write-through", "Write-through cache", false},
		{"prefix matching two options", "Write-", "", true},
		{"no such option", "Redis", "", true},
		{"empty", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opt, err := q.Match(tt.want)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Match(%q) = %q, want an error", tt.want, opt.Label)
				}
				return
			}
			if err != nil {
				t.Fatalf("Match(%q) error: %v", tt.want, err)
			}
			if opt.Label != tt.label {
				t.Errorf("Match(%q) = %q, want %q", tt.want, opt.Label, tt.label)
			}
		})
	}
}

// A refusal that does not say what could have been said instead sends the caller back to
// retry blind, which on this path is worse than having no feature at all.
func TestMatchFailureNamesTheChoicesOnScreen(t *testing.T) {
	q, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	_, err = q.Match("Redis")
	if err == nil {
		t.Fatal("Match() accepted an option that is not on screen")
	}
	for _, label := range q.Labels() {
		if !strings.Contains(err.Error(), label) {
			t.Errorf("refusal %q does not name the on-screen option %q", err, label)
		}
	}
}

// The fingerprint is what makes "abort if the modal changed" mean anything. It has to
// cover what makes an answer mean what it means, and ignore the two things `answer` is
// itself moving — the cursor and the note field.
func TestFingerprintTracksTheQuestionNotTheCursor(t *testing.T) {
	resting, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	moved, err := Parse(pickerNoteTyped)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if resting.Fingerprint() != moved.Fingerprint() {
		t.Error("fingerprint changed when only the cursor and note moved; " +
			"a relay that re-reads between keystrokes would abort on its own keypresses")
	}

	other, err := Parse(pickerWithoutNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if resting.Fingerprint() == other.Fingerprint() {
		t.Error("two different questions share a fingerprint; a modal that advanced " +
			"to its next question would not be detected")
	}
}

// A modal that swaps one option's text is the case that makes index-addressing unsafe.
// The fingerprint has to catch it even though the question and the option count are the
// same.
func TestFingerprintCatchesARelabelledOption(t *testing.T) {
	before, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	// "3. No cache" rather than "No cache": the bare label also appears in the echoed
	// prompt above the dialog, and rewriting that instead would prove nothing.
	relabelled := strings.Replace(pickerWithNotes, "3. No cache", "3. Redis cache", 1)
	if relabelled == pickerWithNotes {
		t.Fatal("fixture no longer contains the option line this test rewrites")
	}
	after, err := Parse(relabelled)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if before.Fingerprint() == after.Fingerprint() {
		t.Error("fingerprint ignored an option being relabelled in place")
	}
}

// The picker draws a preview panel to the right of the option list, so a box border shares
// the option's line. Reading the label without cutting it free is how a relay comes to
// match nothing on the very layout that supports notes.
func TestParseCutsThePreviewPanelOffTheLabel(t *testing.T) {
	q, err := Parse(pickerWithNotes)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	for _, opt := range q.Options {
		if strings.ContainsAny(opt.Label, "┌┐└┘│─") {
			t.Errorf("label %q still carries the preview panel's border", opt.Label)
		}
	}
}

func TestParseRejectsAFrameWithNoDialog(t *testing.T) {
	if _, err := Parse(idlePane); err == nil {
		t.Error("Parse() succeeded on a pane showing no dialog")
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// The note field wraps rather than scrolls, so a note longer than its column renders
// across several lines. Reading only the first would make every long note look like it
// never arrived — and a note that did not arrive aborts the whole answer, which would
// leave this working on short notes only.
func TestParseReadsANoteThatWrapped(t *testing.T) {
	q, err := Parse(pickerNoteWrapped)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	want := "this is a deliberately long note that runs well past the width of the notes " +
		"field so that it wraps onto several rendered lines"
	if q.NoteText != want {
		t.Errorf("NoteText = %q,\nwant %q", q.NoteText, want)
	}
}

// A wrapped note can begin a line with "3. " exactly as an option does. Reading the
// human's own words back as a choice would answer the question with their note.
func TestParseDoesNotReadANoteAsAnOption(t *testing.T) {
	q, err := Parse(pickerNoteWrapped)
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	for _, opt := range q.Options {
		if strings.Contains(q.NoteText, opt.Label) {
			t.Errorf("option %q was read out of the note text", opt.Label)
		}
	}
}
