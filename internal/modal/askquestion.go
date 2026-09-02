// Package modal reads Claude Code's AskUserQuestion picker off a captured pane.
//
// It exists so `agent-msg answer` can relay a human's decision into a modal without the
// human switching panes. That is only safe if the dialog on screen is positively
// identified as a question picker — a conversation the agent opened — rather than a
// permission prompt, which is a gate that exists because the action behind it is hard to
// undo. So everything here is built to say "no, and here is which rule fired" rather than
// to guess.
//
// This package deliberately does not reuse profile.extractPromptArea or the DetectState
// regexes. Those answer a different question ("may anything be typed here?") and they
// answer it by scanning the whole capture, which is how conversation prose came to read
// as an approval dialog twice in this repo's history. Classification here anchors on the
// dialog's own footer and on structure found between rules, not on loose regexes over
// everything on screen.
//
// The footer is the lowest key-hint line, not the frame's last line. Claude Code renders
// the prompt composer below an open dialog when it holds queued text, so the last line is
// as often something the dialog does not own. What keeps scrollback out is therefore the
// structure above the footer — two rules with numbered choices between them — and a bound
// on how far the search may climb. See classify.go and frame.go.
//
// Three files: classify.go decides what kind of dialog is on screen, frame.go finds where
// it sits, and this one reads the picker itself.
package modal

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	// multiQuestionFooter marks a call carrying several questions, rendered as tabs.
	multiQuestionFooter = regexp.MustCompile(`(?i)tab to switch questions`)

	// notesFooter marks the picker offering a note field on the focused option.
	notesFooter = regexp.MustCompile(`(?i)n to add notes`)

	// noteEditorFooter marks the note field having keyboard focus. This is the
	// authority for "the editor is open", not the placeholder text in the field:
	// the placeholder is prose Claude Code composes per question and would drift.
	noteEditorFooter = regexp.MustCompile(`(?i)ctrl\+g to edit in vim`)

	// optionLine matches a rendered choice: an optional cursor, a number, a label.
	optionLine = regexp.MustCompile(`^(\x{276F})?\s*(\d+)\.\s+(\S.*)$`)

	// notesLine matches the note field wherever it is rendered in the dialog body.
	notesLine = regexp.MustCompile(`^Notes:\s*(.*)$`)

	// noteHint is the note field's resting text, shown when no note is set. Matched so
	// it is not mistaken for a note someone wrote.
	noteHint = regexp.MustCompile(`(?i)^press n to add notes$`)

	// previewColumn matches the gap between an option's label and the preview panel
	// drawn to its right, so the label can be cut free of the box border that shares
	// its line.
	previewColumn = regexp.MustCompile(`\s{2,}[\x{250C}\x{2514}\x{2502}\x{251C}\x{2524}\x{2510}\x{2518}]`)

	// tabEntry matches one entry on the multi-question tab bar: its marker and header.
	//
	// Three markers, observed on a live pane 2026-09-01: ☐ a question not yet answered,
	// ☒ one that has been, and ✔ the Submit button that always sits last. The button is
	// not a question and must never be counted as one — it is the key that commits every
	// answer at once.
	tabEntry = regexp.MustCompile(`([\x{2610}\x{2612}\x{2714}])\s*([^\x{2610}\x{2612}\x{2714}←→]+)`)
)

// metaOptions are entries the picker renders alongside the real choices which are not
// answers to the question: they open a different interaction entirely. Excluded from the
// matchable set so a caller cannot land on one by naming it.
var metaOptions = map[string]bool{
	"chat about this": true,
	"type something.": true,
	"type something":  true,
}

// Option is one rendered choice.
type Option struct {
	Index   int    // as rendered, 1-based
	Label   string // the text, with any preview column stripped
	Focused bool   // the cursor (❯) is on this line
}

// Tab is one question of a multi-question call, as its tab bar renders it.
type Tab struct {
	Header   string
	Answered bool
}

// Question is a parsed AskUserQuestion picker.
type Question struct {
	Header  string   // the focused question's short label, e.g. "Approach"
	Tabs    []Tab    // every question in the call, when it carries several
	Prompt  string   // the question itself
	Options []Option // real choices only; meta entries are dropped

	// Multi reports a call carrying several questions, rendered as tabs.
	Multi bool

	// NotesSupported reports the picker offering a note field. Observed to be true
	// only when the tool call gave its options previews — a picker without them has
	// no note field and no `n` binding at all.
	NotesSupported bool

	// NoteEditorOpen reports the note field holding keyboard focus. It matters because
	// Enter means different things on either side of it: on the list it selects the
	// focused option, and in the note editor it submits the note with NO option
	// selected.
	NoteEditorOpen bool

	// NoteText is what the note field currently shows, "" when it shows its resting
	// hint. While the editor is open and empty this holds Claude Code's placeholder
	// prose, so it is only ever tested by substring against text we typed.
	NoteText string
}

// Parse reads the picker in the frame. It is only meaningful once Classify has returned
// DialogQuestion; callers are expected to have checked.
func Parse(capture string) (*Question, error) {
	lines := strings.Split(capture, "\n")
	footerIdx := dialogFooterIndex(lines)
	start, end, ok := dialogRegion(lines, footerIdx)
	if !ok {
		return nil, fmt.Errorf("could not locate the dialog body between its rules")
	}
	footer := strings.TrimSpace(lines[footerIdx])
	body := lines[start:end]

	q := &Question{
		Multi:          multiQuestionFooter.MatchString(footer),
		NotesSupported: notesFooter.MatchString(footer),
		NoteEditorOpen: noteEditorFooter.MatchString(footer),
	}

	// The header sits on the body's first non-empty line. On a multi-question call it
	// is the tab bar, carrying every question's header at once.
	headerLine := ""
	for _, line := range body {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			headerLine = trimmed
			break
		}
	}
	if q.Multi {
		q.Tabs = parseTabs(headerLine)
		q.Header = focusedHeader(q.Tabs)
	} else {
		q.Header = strings.TrimSpace(strings.TrimLeft(headerLine, "☐✔ "))
	}

	firstOption := -1
	for i, line := range body {
		if optionLine.MatchString(strings.TrimSpace(line)) || optionLine.MatchString(line) {
			firstOption = i
			break
		}
	}
	if firstOption < 0 {
		return nil, fmt.Errorf("dialog has no numbered options")
	}

	// The question is the last non-empty line above the choices that is not the header.
	for i := firstOption - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(body[i])
		if trimmed == "" || trimmed == headerLine {
			continue
		}
		q.Prompt = trimmed
		break
	}

	noteStart, noteEnd := noteBlock(body)
	if noteStart >= 0 {
		q.NotesSupported = true
		q.NoteText = readNote(body[noteStart:noteEnd])
	}

	for i, line := range body {
		// Option parsing skips the note block: a note that wrapped onto its own line
		// can begin with "3. " as easily as an option does, and reading the human's
		// own words back as a choice is the worst way to get this wrong.
		if noteStart >= 0 && i >= noteStart && i < noteEnd {
			continue
		}
		opt, previewed, ok := parseOption(line)
		if !ok {
			continue
		}
		// A label only wraps in the preview layout, where the panel beside it narrows
		// the option column. Without a preview each option's description renders on its
		// own line underneath, and joining that would read the description as the label.
		if previewed {
			opt.Label = joinWrapped(opt.Label, body[i+1:optionTail(len(body), noteStart)])
		}
		if metaOptions[strings.ToLower(opt.Label)] {
			continue
		}
		q.Options = append(q.Options, opt)
	}
	if len(q.Options) == 0 {
		return nil, fmt.Errorf("dialog has no answerable options")
	}
	return q, nil
}

// The Question type's own methods — Match, Fingerprint, Diff — are in question.go.

// noteBlock locates the note field's lines within the dialog body, or returns -1.
//
// The field wraps rather than scrolls: a note longer than the column renders as the
// "Notes:" line plus indented continuation lines, ending at the blank line before the
// dialog's closing rule. Reading only the first line would leave every wrapped note
// looking like it failed to arrive, and a note that "did not land" aborts the whole
// answer — so under-reading here is not a cosmetic bug, it is a feature that only works
// on short notes.
func noteBlock(body []string) (int, int) {
	start := -1
	for i, line := range body {
		if notesLine.MatchString(strings.TrimSpace(line)) {
			start = i
			break
		}
	}
	if start < 0 {
		return -1, -1
	}
	end := start + 1
	for end < len(body) && strings.TrimSpace(body[end]) != "" {
		end++
	}
	return start, end
}

// readNote joins the note field's lines into the text it is showing, or "" when it is
// showing its resting hint.
func readNote(block []string) string {
	m := notesLine.FindStringSubmatch(strings.TrimSpace(block[0]))
	if m == nil {
		return ""
	}
	parts := []string{m[1]}
	for _, line := range block[1:] {
		parts = append(parts, line)
	}
	text := normalize(strings.Join(parts, " "))
	if noteHint.MatchString(text) {
		return ""
	}
	return text
}

// parseOption reads one rendered choice, reporting whether a preview panel shared its
// line, or that the line is not a choice at all.
func parseOption(line string) (Option, bool, bool) {
	// Leading whitespace is trimmed but the cursor is not: ❯ has to stay attached to
	// tell a focused line from an unfocused one.
	m := optionLine.FindStringSubmatch(strings.TrimLeft(line, " \t"))
	if m == nil {
		return Option{}, false, false
	}
	index, err := strconv.Atoi(m[2])
	if err != nil {
		return Option{}, false, false
	}
	label, previewed := cutPreview(m[3])
	return Option{
		Index:   index,
		Label:   label,
		Focused: m[1] != "",
	}, previewed, true
}

// cutPreview drops the preview panel that shares a line, reporting whether one was there.
//
// Only when a run of spaces is followed by a box-drawing character: the layout without
// previews puts each option's description on its own line instead, and cutting on spaces
// alone would truncate any label containing two of them.
func cutPreview(label string) (string, bool) {
	loc := previewColumn.FindStringIndex(label)
	if loc == nil {
		return strings.TrimSpace(label), false
	}
	return strings.TrimSpace(label[:loc[0]]), true
}

// joinWrapped appends the label's continuation lines to it.
//
// A label too long for the option column wraps onto the following lines rather than being
// truncated, and the column's width is set by the preview panel of whichever option holds
// the cursor. So the wrap point moves as the cursor moves: reading only the first line
// yields a label that changes while the picker does not, which reads downstream as the
// picker having been replaced mid-answer.
//
// A continuation is a following line that still has the preview panel beside it and leaves
// text to its left. The run ends at the first line that is blank, is another choice, or is
// preview panel alone.
func joinWrapped(label string, rest []string) string {
	parts := []string{label}
	for _, line := range rest {
		if _, _, isOption := parseOption(line); isOption {
			break
		}
		text, previewed := cutPreview(line)
		if !previewed || text == "" {
			break
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " ")
}

// optionTail returns where the choices stop: at the note field if the picker has one,
// which wraps onto indented lines that would otherwise read as a label's continuation.
func optionTail(bodyLen, noteStart int) int {
	if noteStart >= 0 && noteStart < bodyLen {
		return noteStart
	}
	return bodyLen
}

// parseTabs reads the questions off a multi-question tab bar, which renders as
// "←  ☒ Scope  ☐ Reviewer  ☐ Timing  ✔ Submit  →".
//
// The trailing "✔ Submit" is the button that commits every answer, not a fourth question,
// and it carries the ✔ whether or not anything has been answered. Dropping it is what lets
// the remaining entries be counted: ☐ is open, ☒ is answered, and a bar with no ☐ left is a
// picker waiting only for Submit.
// focusedHeader names the tab whose question is on screen: the first still
// unanswered, since the picker advances past each tab as that tab is answered.
// Empty once every tab is answered — the review screen asks nothing.
func focusedHeader(tabs []Tab) string {
	for _, tab := range tabs {
		if !tab.Answered {
			return tab.Header
		}
	}
	return ""
}

func parseTabs(line string) []Tab {
	var tabs []Tab
	for _, m := range tabEntry.FindAllStringSubmatch(line, -1) {
		header := strings.TrimSpace(m[2])
		if header == "" {
			continue
		}
		if m[1] == "✔" {
			continue
		}
		tabs = append(tabs, Tab{Header: header, Answered: m[1] == "☒"})
	}
	return tabs
}

// dialogFooterIndex returns the line holding the dialog's key hints, or -1.
//
// Frame geometry — the footer's line, the body's bounds — lives in frame.go.
