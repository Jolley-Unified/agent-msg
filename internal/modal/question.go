package modal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// What a parsed picker can be asked, once the frame has been read.
//
// Everything here works on a Question and never touches a capture, which is the line
// between this file and askquestion.go: reading a frame is fallible and full of rendering
// lore, and answering questions about what was read should not be.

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

// Diff names the first thing that differs between two readings of a picker, or "" when
// they match.
//
// A fingerprint says only that something moved, and "something moved" hands whoever reads
// the refusal nothing to act on. The frequent cause is not the picker changing at all but
// this package reading it differently between two frames — a label that re-wrapped, a note
// field that appeared. Naming the field is what makes those distinguishable from a modal
// that genuinely advanced.
func (q *Question) Diff(other *Question) string {
	switch {
	case q.Header != other.Header:
		return fmt.Sprintf("the header changed from %q to %q", q.Header, other.Header)
	case q.Prompt != other.Prompt:
		return fmt.Sprintf("the question changed from %q to %q", q.Prompt, other.Prompt)
	case q.Multi != other.Multi:
		return fmt.Sprintf("it went from %d question(s) to several", len(q.Tabs))
	case q.NotesSupported != other.NotesSupported:
		return fmt.Sprintf("the note field went from supported=%t to %t",
			q.NotesSupported, other.NotesSupported)
	case len(q.Options) != len(other.Options):
		return fmt.Sprintf("the choices went from %d to %d: %s | now %s",
			len(q.Options), len(other.Options),
			strings.Join(q.Labels(), " / "), strings.Join(other.Labels(), " / "))
	}
	for i := range q.Options {
		if q.Options[i].Label != other.Options[i].Label {
			return fmt.Sprintf("choice %d changed from %q to %q",
				i+1, q.Options[i].Label, other.Options[i].Label)
		}
	}
	return ""
}
