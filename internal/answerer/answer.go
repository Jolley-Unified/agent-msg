// Package answerer relays a human's decision into an AskUserQuestion picker.
//
// It is a separate verb from send, and deliberately so. send refuses every dialog and
// must keep refusing: tmux-claude-restart.sh depends on that refusal to tell "cancel this
// pane" from "answer whatever dialog is open", and raw send-keys cannot tell the
// difference. Nothing here changes send. Answering a dialog is opt-in, and it is opt-in
// to one specific dialog.
//
// The safety properties, in the order they are enforced:
//
//   - Two independent signals must agree that an AskUserQuestion picker is on screen —
//     the session registry's own waitingFor, and the dialog footer. Either alone can be
//     wrong; a permission prompt, /model and the rewind menu each fail both.
//   - Options are addressed by text. An index means nothing once a list re-renders.
//   - A note is part of the answer, not a decoration. If one was asked for and cannot be
//     delivered, nothing is selected at all — because "option 1" plus a note that
//     redefines option 1 is a different decision from bare "option 1".
//   - The frame is re-read before every keystroke and again before the one that commits.
//   - Delivery is confirmed from the screen afterwards, not assumed from the keystrokes.
package answerer

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/eventlog"
	"github.com/joshuajolley/agent-msg/internal/messenger"
	"github.com/joshuajolley/agent-msg/internal/modal"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// Options configures one relayed answer.
type Options struct {
	Target string

	// Option is the label the caller expects to select, matched against the screen.
	Option string

	// Note is the text to attach to that option, "" for none. Delivered atomically with
	// the selection or not at all.
	Note string

	DryRun  bool
	Verbose bool
	Timeout time.Duration
}

// Result describes what was actually answered.
type Result struct {
	Header        string
	Prompt        string
	MatchedLabel  string
	Options       []string
	NoteDelivered bool
	SessionStatus string
}

// sessionDir is the registry directory to read, empty for Claude Code's own. A variable
// so a test can stand up a registry describing a pane that does not exist; the abort path
// this verb owes its caller is not something to prove by racing a live modal.
var sessionDir string

// answerContext carries state across the pipeline steps.
type answerContext struct {
	opts      Options
	ctx       context.Context
	result    *Result
	sessionID string
	question  *modal.Question
	target    modal.Option
}

// Answer relays one decision into the picker on the target pane.
func Answer(opts Options) (result *Result, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	ac := &answerContext{opts: opts, ctx: ctx, result: &Result{}}
	started := time.Now()
	defer func() { ac.record(started, err) }()

	if err := ac.resolveAndClassify(); err != nil {
		return nil, err
	}
	if err := ac.planAnswer(); err != nil {
		return nil, err
	}
	if opts.DryRun {
		return ac.result, nil
	}

	lock, err := messenger.AcquireTargetLock(opts.Target, ctx.Done())
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	if err := ac.deliver(); err != nil {
		return nil, err
	}
	return ac.result, nil
}

// resolveAndClassify establishes that an answerable picker is on the target pane.
func (ac *answerContext) resolveAndClassify() error {
	if err := tmux.ValidateTarget(ac.opts.Target); err != nil {
		return err
	}
	if err := ac.requireQuestionSession(); err != nil {
		return err
	}
	capture, err := ac.capture()
	if err != nil {
		return err
	}
	return ac.requireQuestionFrame(capture)
}

// requireQuestionSession checks the registry signal: Claude Code's own report of what it
// is waiting on.
//
// A missing entry is unknown, never permission to proceed — the same rule send follows.
// Here it matters more, because the states this has to exclude (a startup trust dialog, a
// pane whose session died) are exactly the ones with no entry to read.
func (ac *answerContext) requireQuestionSession() error {
	pid, err := tmux.PanePID(ac.opts.Target)
	if err != nil {
		return refusedf("could not resolve the pane's process for %s: %v; "+
			"answer needs the session registry entry to confirm what the dialog is",
			ac.opts.Target, err)
	}
	sess, err := session.NewStore(sessionDir).ForProcess(pid)
	if err != nil {
		return refusedf("no Claude Code session registry entry for %s (%v); "+
			"answer requires one to confirm the dialog is a question picker and not a "+
			"permission prompt. It will succeed once the session is registered",
			ac.opts.Target, err)
	}
	ac.sessionID = sess.SessionID
	ac.result.SessionStatus = sess.Describe()

	if sess.WaitingFor != modal.WaitingForQuestion {
		return refusedf("session on %s reports %q, not %q; "+
			"answer only relays an AskUserQuestion picker. "+
			"A permission prompt reports \"permission prompt\" and is never answerable here — "+
			"that gate exists because the action behind it is hard to undo. "+
			"It will succeed when the pane is showing a question the agent asked",
			ac.opts.Target, sess.Describe(), modal.WaitingForQuestion)
	}
	return nil
}

// requireQuestionFrame checks the screen signal and parses the picker.
func (ac *answerContext) requireQuestionFrame(capture string) error {
	switch kind := modal.Classify(capture); kind {
	case modal.DialogQuestion:
	case modal.DialogPermission:
		return refusedf("%s is showing a permission prompt, not a question picker; "+
			"refusing. Approval gates are answered by a human, never relayed", ac.opts.Target)
	default:
		return refusedf("%s is showing a %s dialog that could not be identified as an "+
			"AskUserQuestion picker; refusing rather than guessing which keystroke answers it. "+
			"It will succeed on a pane whose dialog footer reads "+
			"\"Enter to select · ↑/↓ to navigate\"", ac.opts.Target, kind)
	}

	q, err := modal.Parse(capture)
	if err != nil {
		return refusedf("%s is showing a question picker that could not be read (%v); "+
			"refusing rather than pressing keys at a dialog whose shape is unknown", ac.opts.Target, err)
	}
	ac.question = q
	ac.result.Header = q.Header
	ac.result.Prompt = q.Prompt
	ac.result.Options = q.Labels()
	return nil
}

// planAnswer settles which option will be selected and whether the note can ride with it.
//
// Every check here happens before a single keystroke, because the abort this verb owes
// its caller — a note that cannot be delivered means nothing is selected — is only free
// while nothing has been pressed yet.
func (ac *answerContext) planAnswer() error {
	q := ac.question
	if q.Multi {
		return refusedf("%s is showing a multi-question picker (%s); refusing. "+
			"Tab switches between them and blind keystrokes answer whichever has focus — "+
			"and one was observed advancing to its next question on its own, which makes "+
			"any read of it stale before the keystroke lands. Answer this one at the pane",
			ac.opts.Target, strings.Join(q.Headers, ", "))
	}

	target, err := q.Match(ac.opts.Option)
	if err != nil {
		return refusedf("%s: %v", ac.opts.Target, err)
	}
	ac.target = target
	ac.result.MatchedLabel = target.Label

	if ac.opts.Note == "" {
		return nil
	}
	if strings.ContainsAny(ac.opts.Note, "\r\n") {
		return refusedf("the note contains a newline; refusing. Enter inside the note field " +
			"submits the note with NO option selected, so a multi-line note would deliver a " +
			"different decision than the one asked for. Send a single-line note")
	}
	if !q.NotesSupported {
		return refusedf("%s is showing a question picker with no note field — its footer "+
			"offers no \"n to add notes\", which is how a picker renders when the tool call "+
			"gave its options no previews. Refusing to select %q without the note, because "+
			"a bare selection is a different answer. Re-ask without --note to select it anyway",
			ac.opts.Target, target.Label)
	}
	ac.result.NoteDelivered = true
	return nil
}

// capture reads the target pane.
func (ac *answerContext) capture() (string, error) {
	out, err := tmux.CapturePaneContent(ac.opts.Target)
	if err != nil {
		return "", fmt.Errorf("capture pane: %w", err)
	}
	return out, nil
}

// record appends one event describing what this answer did. Dry runs write nothing —
// nothing happened to record.
func (ac *answerContext) record(started time.Time, err error) {
	if ac.opts.DryRun {
		return
	}
	event := eventlog.Event{
		Kind:          eventlog.KindAnswer,
		Outcome:       outcomeOf(err),
		Session:       ac.sessionID,
		Target:        ac.opts.Target,
		SessionStatus: ac.result.SessionStatus,
		LatencyMS:     time.Since(started).Milliseconds(),
		Option:        ac.result.MatchedLabel,
		Noted:         ac.opts.Note != "",
	}
	if err != nil {
		event.Error = err.Error()
	}
	eventlog.Append(event)
}

func logVerbose(verbose bool, format string, args ...any) {
	if verbose {
		fmt.Fprintf(logDest, "[agent-msg] "+format+"\n", args...)
	}
}
