package modal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Captures taken off live panes during real work, rather than off a pane this repo's
// harness drove. The harness only ever asked for short options on a narrow pane, so every
// fixture it produced fit its column and none of them wrapped — which is why the shapes
// below all passed a green suite and then refused in the field.
//
// Provenance for each file is in specs/2026-09-01-fix-agent-msg-picker/specimens, which
// keeps the `capture-pane -e` form alongside. The `-p` form is what the parser is handed,
// so the `-p` form is what is stored here.

func loadCapture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading capture: %v", err)
	}
	return string(b)
}

// mc-rename-slug:0.0, 2026-09-01 15:34. Three defects in one frame: the prompt composer
// holds a queued message and renders BELOW the picker's footer, the option labels wrap
// onto continuation lines, and the call carries three questions as tabs.
const wrappedMultiComposer = "picker-wrapped-multi-composer.txt"

func TestClassifyReadsPastTheComposerBelowTheFooter(t *testing.T) {
	capture := loadCapture(t, wrappedMultiComposer)

	if got := Classify(capture); got != DialogQuestion {
		t.Errorf("Classify = %q, want %q; the footer is not the frame's last line here — "+
			"the composer holding a queued message is", got, DialogQuestion)
	}
}

func TestParseJoinsLabelsWrappedByThePreviewColumn(t *testing.T) {
	q, err := Parse(loadCapture(t, wrappedMultiComposer))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	want := []string{
		"Leave a symlink at the old path",
		"Message the pane",
		"Both",
		"Nothing — accept it",
	}
	got := q.Labels()
	if len(got) != len(want) {
		t.Fatalf("read %d options %q, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("option %d = %q, want %q", i+1, got[i], want[i])
		}
	}
}

// The refusal that made this specimen worth keeping: the caller named the whole label and
// was told no option matched, because only the first rendered line had been read.
func TestMatchResolvesTheFullWrappedLabel(t *testing.T) {
	q, err := Parse(loadCapture(t, wrappedMultiComposer))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	opt, err := q.Match("Leave a symlink at the old path")
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if opt.Index != 1 {
		t.Errorf("matched option %d, want 1", opt.Index)
	}
	if !opt.Focused {
		t.Error("option 1 holds the cursor in this frame; Focused is false")
	}
}

func TestParseReadsTheTabsAndThePromptOfTheFocusedQuestion(t *testing.T) {
	q, err := Parse(loadCapture(t, wrappedMultiComposer))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if !q.Multi {
		t.Error("Multi is false; the footer carries \"Tab to switch questions\"")
	}
	if want := "Mid-phase rename: how does the running agent survive its spec dir moving?"; q.Prompt != want {
		t.Errorf("Prompt = %q, want %q", q.Prompt, want)
	}
	if q.NotesSupported != true {
		t.Error("NotesSupported is false; the frame shows a Notes field and the footer offers n")
	}
	if q.NoteEditorOpen {
		t.Error("NoteEditorOpen is true; the footer carries no ctrl+g hint in this frame")
	}
}

// The frames below come from scripts/picker-variants.sh, which drives a real session
// through each picker shape. They are the shapes live-harness.sh never rendered, which is
// why every one of them reached production unexercised.

// No preview column: each option's description renders on its own line underneath it.
// Joining a wrapped label must not reach into that — the description is not part of the
// label, and gluing it on would make every option here unmatchable.
func TestParseKeepsDescriptionsOutOfLabelsWithoutAPreviewColumn(t *testing.T) {
	q, err := Parse(loadCapture(t, "live-02-no-preview.txt"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, label := range q.Labels() {
		if len(label) > 40 {
			t.Errorf("label %q looks like it swallowed the description line below it", label)
		}
	}
	if _, err := q.Match("Wait for review"); err != nil {
		t.Errorf("Match(%q): %v", "Wait for review", err)
	}
}

// A label wrapped over three rendered lines, beside a preview panel that contains its own
// numbered list. Those numbers are inside the panel's border, so they must not read as
// choices — a picker that grew four phantom options would refuse every real answer as
// ambiguous.
func TestParseJoinsAThreeLineLabelAndIgnoresNumbersInsideThePreview(t *testing.T) {
	q, err := Parse(loadCapture(t, "live-03-wrapped-labels.txt"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if len(q.Options) != 2 {
		t.Fatalf("read %d options %q, want 2; the preview panel's numbered list is not a choice",
			len(q.Options), q.Labels())
	}
	want := "Always allow the rename and migrate everything downstream"
	if q.Options[0].Label != want {
		t.Errorf("option 1 = %q, want %q", q.Options[0].Label, want)
	}
}

// The composer holding a queued message, rendering below the picker's footer. This is the
// state `send` itself creates, so a relay that queued a message and then tried to answer
// was reliably refusing on its own output.
func TestClassifyAndParseWithAQueuedMessageUnderTheFooter(t *testing.T) {
	capture := loadCapture(t, "live-05-composer-below-footer.txt")

	if got := Classify(capture); got != DialogQuestion {
		t.Fatalf("Classify = %q, want %q", got, DialogQuestion)
	}
	q, err := Parse(capture)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := q.Match("Write-behind"); err != nil {
		t.Errorf("Match: %v", err)
	}
}

// The note editor open with text someone else typed. NoteEditorOpen is what tells `answer`
// that every key means something different — n types an "n", Enter submits a notes-only
// answer — so it has to be true here or the relay presses keys in the wrong mode.
func TestParseSeesTheNoteEditorHoldingForeignText(t *testing.T) {
	q, err := Parse(loadCapture(t, "live-06-note-editor-open.txt"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !q.NoteEditorOpen {
		t.Error("NoteEditorOpen = false; the footer carries the ctrl+g hint in this frame")
	}
	if !strings.Contains(q.NoteText, "half a thought someone left behind") {
		t.Errorf("NoteText = %q, want the text typed into the field", q.NoteText)
	}
}

// A tab bar after one of three questions was answered. The markers are the whole point:
// ☒ answered, ☐ still open, and a ✔ Submit button that is not a question at all.
func TestParseReadsAnAnsweredTabAsAnswered(t *testing.T) {
	q, err := Parse(loadCapture(t, "live-04-multi-question-after.txt"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	want := []Tab{
		{Header: "Scope", Answered: true},
		{Header: "Reviewer", Answered: false},
		{Header: "Timing", Answered: false},
	}
	if len(q.Tabs) != len(want) {
		t.Fatalf("read %d tabs %v, want %d", len(q.Tabs), q.Tabs, len(want))
	}
	for i := range want {
		if q.Tabs[i] != want[i] {
			t.Errorf("tab %d = %+v, want %+v", i, q.Tabs[i], want[i])
		}
	}
}

// Header is what a relay reports back as the question it answered, so on a multi-question
// call it has to name the tab actually on screen. The capture pins which one that is: its
// bar reads "☒ Scope ☐ Reviewer ☐ Timing" and the question under it is Reviewer's.
func TestTheHeaderNamesTheTabOnScreenNotTheFirstOne(t *testing.T) {
	q, err := Parse(loadCapture(t, "live-04-multi-question-after.txt"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if q.Prompt != "Who reviews it?" {
		t.Fatalf("the capture shows %q, so it no longer pins the focused tab", q.Prompt)
	}
	if q.Header != "Reviewer" {
		t.Errorf("Header = %q, want %q — the answered tab is being reported", q.Header, "Reviewer")
	}
}

// The footer anchor was loosened so a composer rendering below a dialog stops hiding it.
// This is what that loosening could have cost: the same composer below an APPROVAL gate,
// where reading further up the frame must still find the gate and still refuse.
//
// Derived, not captured — the live sweep runs with permissions bypassed and never produces
// a gate. The gate half is the verbatim permissionPrompt fixture; the composer line below
// it is the same shape variant 5 captured on a live pane.
func TestAGateStaysAGateWithAComposerBelowIt(t *testing.T) {
	withComposer := permissionPrompt +
		"\n\n  › Message from @agent-msg: [cos:0.0 -> mc-x:0.0] queued while the gate is up\n"

	if got := Classify(permissionPrompt); got != DialogPermission {
		t.Fatalf("Classify(gate) = %q, want %q", got, DialogPermission)
	}
	if got := Classify(withComposer); got != DialogPermission {
		t.Errorf("Classify(gate + composer below it) = %q, want %q; "+
			"the looser footer search must not read past a gate", got, DialogPermission)
	}
}

// The bound on how far above the last line a footer may sit is what keeps the loosened
// search from reaching into the conversation. A pane at rest whose scrollback quotes a key
// hint is not a dialog.
func TestQuotedKeyHintsInScrollbackAreNotADialog(t *testing.T) {
	quoting := `⏺ The picker's footer reads "Enter to select · ↑/↓ to navigate · Esc to cancel",
  which is how the classifier tells it from an approval gate.

✻ Worked for 3s · done 2:39 PM

───────────────────────────────────────────────────────────────────────────────
❯
───────────────────────────────────────────────────────────────────────────────
  5h:12%(4h30m)▲3 wk:3%(6d10h)▼12 | ctx:6%
  ⏵⏵ bypass permissions on`

	if got := Classify(quoting); got == DialogQuestion {
		t.Error("Classify read quoted key hints in the scrollback as a live picker")
	}
}

// A fingerprint says only that something moved. What moved is what the caller needs, and
// the likeliest answer is not "the agent asked something else" but "this package read the
// same screen differently" — a label that re-wrapped when the cursor moved, which is the
// defect that produced two aborts in the field with an identical question on screen.
func TestDiffNamesTheFieldThatChanged(t *testing.T) {
	base, err := Parse(loadCapture(t, wrappedMultiComposer))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	t.Run("a re-wrapped label is named as a changed choice", func(t *testing.T) {
		other := *base
		other.Options = append([]Option(nil), base.Options...)
		other.Options[0].Label = "Leave a symlink at the"

		got := base.Diff(&other)
		if !strings.Contains(got, "choice 1") || !strings.Contains(got, "old path") {
			t.Errorf("Diff = %q; it should name which choice moved and both readings", got)
		}
	})

	t.Run("a different question is named as the question", func(t *testing.T) {
		other := *base
		other.Prompt = "Something else entirely?"

		got := base.Diff(&other)
		if !strings.Contains(got, "question changed") {
			t.Errorf("Diff = %q; it should say the question itself changed", got)
		}
	})

	t.Run("two readings of one frame differ in nothing", func(t *testing.T) {
		again, err := Parse(loadCapture(t, wrappedMultiComposer))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := base.Diff(again); got != "" {
			t.Errorf("Diff = %q, want none", got)
		}
	})
}
