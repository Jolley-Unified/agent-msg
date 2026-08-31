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
// dialog's own footer — the last non-empty line of the frame, which a dialog owns and
// scrollback cannot reach — and on structure found between rules, not on loose regexes
// over everything on screen.
package modal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// DialogKind is what the frame's footer says is on screen.
type DialogKind string

const (
	// DialogNone means no dialog owns the keyboard.
	DialogNone DialogKind = "none"

	// DialogQuestion is the AskUserQuestion picker — the only answerable kind.
	DialogQuestion DialogKind = "question"

	// DialogPermission is a tool-approval gate. Never answerable: automating around it
	// defeats the only reason it is there.
	DialogPermission DialogKind = "permission"

	// DialogOther is a dialog that is neither — the rewind menu, /model, a startup
	// trust prompt. Not answerable, because it was not positively identified.
	DialogOther DialogKind = "other"
)

// WaitingForQuestion is the session registry's waitingFor value for an AskUserQuestion
// picker. Observed alongside "permission prompt" for an approval gate and "dialog open"
// for /model, so it separates the answerable case from the rest on its own.
//
// This is the second of the two signals `answer` requires, and it is independent of the
// screen: the registry is written by Claude Code about itself, where the footer is
// something a terminal renders. Both have to agree.
const WaitingForQuestion = "input needed"

var (
	// questionFooter is the picker's key-hint line. Both halves are required: the
	// permission prompt's footer ("Esc to cancel · Tab to amend · ctrl+e to explain")
	// has neither, and /model's ("Enter to set as default · s to use this session
	// only · Esc to cancel") has no navigation hint.
	questionFooterSelect   = regexp.MustCompile(`(?i)enter to select`)
	questionFooterNavigate = regexp.MustCompile(`(?i)to navigate`)

	// permissionFooter matches an approval gate's own key hints.
	permissionFooter = regexp.MustCompile(`(?i)tab to amend|ctrl\+e to explain`)

	// permissionBody matches the approval gate's wording. Checked only inside the
	// dialog region, never across the whole capture — that whole-frame scan is what
	// made ordinary prose read as an approval prompt.
	permissionBody = regexp.MustCompile(`(?i)do you want to proceed|requires approval|allow .* to`)

	// anyDialogFooter is the generic "a dialog is up" hint, mirroring the footer test
	// profile.DetectState already uses. It is what makes an unclassifiable dialog
	// report DialogOther rather than DialogNone.
	anyDialogFooter = regexp.MustCompile(`(?i)esc to cancel|enter to (select|confirm|continue|set)|to navigate|tab to (switch|amend)|esc to keep`)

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

	// tabMarker splits the multi-question tab bar into its per-question headers.
	tabMarker = regexp.MustCompile(`[\x{2610}\x{2714}]\s*`)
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

// Question is a parsed AskUserQuestion picker.
type Question struct {
	Header  string   // the question's short label, e.g. "Approach"
	Headers []string // every tab's header, when the call carries several questions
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

// Classify says what kind of dialog the frame is showing.
//
// The footer is the whole basis, and it is read as one line — the last non-empty line of
// the capture. A dialog owns that line; conversation text cannot reach it however closely
// the prose happens to resemble a key hint. Permission is tested before question so a
// gate that somehow rendered both sets of hints keeps the refusing label.
func Classify(capture string) DialogKind {
	footer := lastNonEmpty(capture)
	if footer == "" {
		return DialogNone
	}
	if permissionFooter.MatchString(footer) {
		return DialogPermission
	}
	if questionFooterSelect.MatchString(footer) && questionFooterNavigate.MatchString(footer) {
		// The footer is necessary, not sufficient. A picker also has a body with
		// numbered choices, and it must not be an approval gate wearing picker hints.
		lines := strings.Split(capture, "\n")
		start, end, ok := dialogRegion(lines)
		if !ok {
			return DialogOther
		}
		body := strings.Join(lines[start:end], "\n")
		if permissionBody.MatchString(body) {
			return DialogPermission
		}
		if !hasOptionLines(lines[start:end]) {
			return DialogOther
		}
		return DialogQuestion
	}
	if anyDialogFooter.MatchString(footer) {
		return DialogOther
	}
	return DialogNone
}

// Parse reads the picker in the frame. It is only meaningful once Classify has returned
// DialogQuestion; callers are expected to have checked.
func Parse(capture string) (*Question, error) {
	lines := strings.Split(capture, "\n")
	start, end, ok := dialogRegion(lines)
	if !ok {
		return nil, fmt.Errorf("could not locate the dialog body between its rules")
	}
	footer := lastNonEmpty(capture)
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
		q.Headers = parseTabs(headerLine)
		if len(q.Headers) > 0 {
			q.Header = q.Headers[0]
		}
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
		opt, ok := parseOption(line)
		if !ok || metaOptions[strings.ToLower(opt.Label)] {
			continue
		}
		q.Options = append(q.Options, opt)
	}
	if len(q.Options) == 0 {
		return nil, fmt.Errorf("dialog has no answerable options")
	}
	return q, nil
}

// Focused returns the option the cursor is on.
func (q *Question) Focused() (Option, bool) {
	for _, opt := range q.Options {
		if opt.Focused {
			return opt, true
		}
	}
	return Option{}, false
}

// Labels returns every answerable label, for refusal messages that have to tell a caller
// what it could have said instead.
func (q *Question) Labels() []string {
	out := make([]string, 0, len(q.Options))
	for _, opt := range q.Options {
		out = append(out, opt.Label)
	}
	return out
}

// Match resolves a caller's expected label against what is on screen.
//
// By text, never by index: an index means nothing if the list re-renders or the modal
// advances to its next question, and the two picker layouts observed do not even number
// their entries the same way. An exact match wins outright; failing that a
// case-insensitive one, and failing that a unique prefix — which is what makes a label
// truncated by a narrow pane still resolvable. Anything ambiguous is an error, because
// picking one of two plausible readings is exactly the silent wrong answer this verb
// exists to avoid.
func (q *Question) Match(want string) (Option, error) {
	want = normalize(want)
	if want == "" {
		return Option{}, fmt.Errorf("no option text given")
	}
	if metaOptions[strings.ToLower(want)] {
		return Option{}, fmt.Errorf(
			"%q is the picker's own escape hatch, not an answer to the question; "+
				"answer with one of: %s", want, strings.Join(q.Labels(), " | "))
	}

	var exact, fold, prefix []Option
	for _, opt := range q.Options {
		label := normalize(opt.Label)
		switch {
		case label == want:
			exact = append(exact, opt)
		case strings.EqualFold(label, want):
			fold = append(fold, opt)
		case strings.HasPrefix(strings.ToLower(label), strings.ToLower(want)):
			prefix = append(prefix, opt)
		}
	}
	for _, tier := range [][]Option{exact, fold, prefix} {
		switch len(tier) {
		case 1:
			return tier[0], nil
		case 0:
			continue
		default:
			return Option{}, fmt.Errorf(
				"%q matches %d options on screen; give the full label. On screen: %s",
				want, len(tier), strings.Join(q.Labels(), " | "))
		}
	}
	return Option{}, fmt.Errorf(
		"no option on screen matches %q. On screen: %s",
		want, strings.Join(q.Labels(), " | "))
}

// Fingerprint identifies this rendering of this question.
//
// Compared before every keystroke and again before the one that commits. It covers what
// makes an answer mean what it means — the question, the choices, their order, whether a
// note can be attached — and deliberately not the cursor position or the note text, which
// this verb is itself moving. A changed fingerprint means the modal is no longer the one
// that was read, and the only safe response is to stop: an AskUserQuestion modal was
// observed changing content between two reads seconds apart, and a multi-question one
// advancing to its next question on its own.
func (q *Question) Fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "header=%s\x00prompt=%s\x00multi=%t\x00notes=%t\x00",
		q.Header, q.Prompt, q.Multi, q.NotesSupported)
	for _, opt := range q.Options {
		fmt.Fprintf(h, "opt=%d:%s\x00", opt.Index, opt.Label)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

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

// parseOption reads one rendered choice, or reports that the line is not one.
func parseOption(line string) (Option, bool) {
	// Leading whitespace is trimmed but the cursor is not: ❯ has to stay attached to
	// tell a focused line from an unfocused one.
	m := optionLine.FindStringSubmatch(strings.TrimLeft(line, " \t"))
	if m == nil {
		return Option{}, false
	}
	index, err := strconv.Atoi(m[2])
	if err != nil {
		return Option{}, false
	}
	return Option{
		Index:   index,
		Label:   cutPreview(m[3]),
		Focused: m[1] != "",
	}, true
}

// cutPreview drops the preview panel that shares an option's line.
//
// Only when a run of spaces is followed by a box-drawing character: the layout without
// previews puts each option's description on its own line instead, and cutting on spaces
// alone would truncate any label containing two of them.
func cutPreview(label string) string {
	if loc := previewColumn.FindStringIndex(label); loc != nil {
		label = label[:loc[0]]
	}
	return strings.TrimSpace(label)
}

// hasOptionLines reports whether a region contains rendered choices.
func hasOptionLines(body []string) bool {
	for _, line := range body {
		if _, ok := parseOption(line); ok {
			return true
		}
	}
	return false
}

// parseTabs reads the per-question headers off a multi-question tab bar, which renders as
// "←  ☐ Scope  ☐ Reviewer  ☐ Submit  ✔ Submit  →".
// A tab already answered renders under a second marker alongside its unanswered form, so
// names are deduplicated: the same header twice reads as a parsing bug to whoever is
// handed the refusal that lists them.
func parseTabs(line string) []string {
	var headers []string
	seen := map[string]bool{}
	for _, part := range tabMarker.Split(line, -1) {
		part = strings.TrimSpace(strings.Trim(part, "←→ "))
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		headers = append(headers, part)
	}
	return headers
}

// dialogRegion returns the half-open line range holding the dialog's body.
//
// Anchored on the two rules Claude Code draws around a dialog, found by walking up from
// the footer. Walking up from the footer rather than down from the top is what keeps
// scrollback out: however many rules the conversation above contains, the two nearest the
// footer are the dialog's own.
func dialogRegion(lines []string) (int, int, bool) {
	footer := lastNonEmptyIndex(lines)
	if footer < 0 {
		return 0, 0, false
	}

	bottom := -1
	for i := footer - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			bottom = i
			break
		}
	}
	if bottom < 1 {
		return 0, 0, false
	}
	top := -1
	for i := bottom - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			top = i
			break
		}
	}
	if top < 0 || bottom-top <= 1 {
		return 0, 0, false
	}
	return top + 1, bottom, true
}

// isRule reports whether a line is one of the dialog's horizontal rules.
//
// Strict — every rune must be a horizontal box-drawing character — where the sibling
// check in package profile matches any line merely containing a run of them. That
// looseness is load-bearing there and wrong here: a preview panel's own border
// ("┌────────┐") and the option line that shares its row both contain long dash runs, and
// treating either as a rule would cut the dialog body in half.
func isRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r != '─' && r != '━' {
			return false
		}
	}
	return true
}

func lastNonEmpty(capture string) string {
	lines := strings.Split(capture, "\n")
	if i := lastNonEmptyIndex(lines); i >= 0 {
		return strings.TrimSpace(lines[i])
	}
	return ""
}

func lastNonEmptyIndex(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return i
		}
	}
	return -1
}

// normalize collapses internal whitespace so a label wrapped or padded by the renderer
// still compares equal to what a caller typed.
func normalize(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
