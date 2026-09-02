package modal

import (
	"regexp"
	"strings"
)

// What kind of dialog a frame is showing, and the rules that decide.
//
// The job here is to say no with a reason. Reading the picker itself is question.go's;
// this file only has to be certain enough that pressing keys is safe, and that certainty
// comes from two things agreeing — the dialog's own footer, and the shape of the body
// above it.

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
)

// Classify says what kind of dialog the frame is showing.
//
// The footer is the whole basis. It is the lowest key-hint line in the frame, not the
// lowest line: Claude Code renders the prompt composer *below* an open dialog whenever it
// holds queued or typed text, and a "Jump to bottom" hint can sit there too. Reading the
// last non-empty line instead made a live picker classify as no dialog at all, refusing
// with the composer's own contents as the evidence.
//
// What keeps that from re-admitting scrollback prose is not the line's position but what
// has to be above it: two rules with numbered choices between them. Prose that quotes a
// key hint does not also draw itself a dialog. Permission is tested before question so a
// gate that somehow rendered both sets of hints keeps the refusing label.
func Classify(capture string) DialogKind {
	lines := strings.Split(capture, "\n")
	footerIdx := dialogFooterIndex(lines)
	if footerIdx < 0 {
		return DialogNone
	}
	footer := strings.TrimSpace(lines[footerIdx])
	if permissionFooter.MatchString(footer) {
		return DialogPermission
	}
	if questionFooterSelect.MatchString(footer) && questionFooterNavigate.MatchString(footer) {
		// The footer is necessary, not sufficient. A picker also has a body with
		// numbered choices, and it must not be an approval gate wearing picker hints.
		start, end, ok := dialogRegion(lines, footerIdx)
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
	return DialogOther
}

// hasOptionLines reports whether a region contains rendered choices.
func hasOptionLines(body []string) bool {
	for _, line := range body {
		if _, _, ok := parseOption(line); ok {
			return true
		}
	}
	return false
}
