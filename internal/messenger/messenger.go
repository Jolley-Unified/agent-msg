package messenger

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/eventlog"
	"github.com/joshuajolley/agent-msg/internal/format"
	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// readyPollInterval is how often the target's state is re-checked while waiting.
const readyPollInterval = 500 * time.Millisecond

// clearSettleDelay gives the TUI time to repaint after the clear keystroke, so the
// verification capture reflects the cleared state rather than the previous frame. A
// variable so tests can shrink it.
var clearSettleDelay = 150 * time.Millisecond

// SendOptions configures a message send operation.
type SendOptions struct {
	Target  string
	Message string
	Respond bool
	DryRun  bool
	Timeout time.Duration
	Verbose bool

	// Force skips waiting for a busy target and injects immediately. It does not
	// override the refusals — a dialog or approval prompt is still declined, because
	// injecting there answers a question meant for a human.
	Force bool

	// Raw sends the message body with no routing header. Required for slash commands:
	// Claude Code only intercepts a line that begins with "/", so a prefixed "/compact"
	// arrives as ordinary text and does nothing.
	Raw bool

	// Transport selects delivery: TransportAuto, TransportPeer, or TransportTmux.
	Transport Transport

	// PeerSession targets a standalone peer-capable session with no tmux pane
	// (such as a Claude Desktop GUI session). When set, delivery uses the peer
	// socket directly and never falls back to tmux.
	PeerSession *session.Session
}

// Transport names how a message reaches the target.
type Transport string

const (
	// TransportAuto prefers the peer socket and falls back to tmux.
	TransportAuto Transport = "auto"
	// TransportPeer refuses to fall back — a target with no live socket is an error.
	TransportPeer Transport = "peer"
	// TransportTmux types into the pane, the only path that reaches the TUI's own input
	// interception.
	TransportTmux Transport = "tmux"
)

// SendResult contains the outcome of a send operation.
type SendResult struct {
	TargetState    profile.State
	SessionStatus  string // as reported by the session registry, "" when unknown
	ProfileName    string
	SavedPrompt    string
	MessageSent    string
	RestoredPrompt bool

	// Transport is how the message actually went, which on TransportAuto is only known
	// after the fact.
	Transport Transport
}

// sendContext holds shared state across the send pipeline steps.
type sendContext struct {
	opts        SendOptions
	ctx         context.Context
	prof        profile.TUIProfile
	captureFunc CaptureFunc
	result      *SendResult
	savedObs    profile.Observation
	sessions    *session.Store
	panePID     int    // 0 when the pane's pid could not be resolved
	sessionPID  int    // pid owning the registry entry; 0 when there is none
	sessionID   string // target's session id, "" when it has no registry entry
	waited      time.Duration
}

// recordSend appends one event describing what this send did.
//
// Dry runs are skipped: nothing was sent, and a log of things that did not happen is
// worse than no log. Everything else is recorded, including the failures — especially
// the failures, since the silent 120-second timeout that swallowed a handoff request is
// the specific event this log exists to have caught.
func (sc *sendContext) recordSend(started time.Time, err error) {
	if sc.opts.DryRun {
		return
	}
	event := eventlog.Event{
		Kind:          eventlog.KindSend,
		Outcome:       outcomeOf(err),
		Session:       sc.sessionID,
		Target:        sc.opts.Target,
		PaneState:     sc.result.TargetState.String(),
		SessionStatus: sc.result.SessionStatus,
		WaitMS:        sc.waited.Milliseconds(),
		LatencyMS:     time.Since(started).Milliseconds(),
		Raw:           sc.opts.Raw,
		Forced:        sc.opts.Force,
		Transport:     string(sc.result.Transport),
	}
	if err != nil {
		event.Error = err.Error()
	}
	eventlog.Append(event)
}

// Send orchestrates the full message delivery flow.
//
// Named returns so the event log can record what actually happened on every path out,
// including the ones that fail early. A send that vanished without trace is the thing
// this exists to make impossible.
func Send(opts SendOptions) (result *SendResult, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	sc := &sendContext{
		opts:     opts,
		ctx:      ctx,
		result:   &SendResult{},
		sessions: session.NewStore(""),
	}

	started := time.Now()
	defer func() { sc.recordSend(started, err) }()

	if err := sc.resolvePane(); err != nil {
		return nil, err
	}
	if done, err := sc.trySendPeer(); done {
		return sc.result, err
	}
	if err := sc.detectProfile(); err != nil {
		return nil, err
	}
	sc.result.Transport = TransportTmux

	// Taken before the readiness wait, not after: two senders that both wait for the
	// same pane become ready at the same instant, and whichever of them checks first
	// has no advantage unless the lock also covers the injection that follows.
	lock, err := AcquireTargetLock(opts.Target, ctx.Done())
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	if err := sc.waitUntilReady(); err != nil {
		return nil, err
	}
	if err := sc.handleTypingLull(); err != nil {
		return nil, err
	}
	if err := sc.captureAndFormat(); err != nil {
		return nil, err
	}
	if opts.DryRun {
		return sc.result, nil
	}
	if err := sc.injectAndVerify(); err != nil {
		return nil, err
	}
	if err := sc.restorePrompt(); err != nil {
		return nil, err
	}

	logVerbose(opts.Verbose, "message delivered successfully")
	return sc.result, nil
}

// resolvePane validates the target exists and joins it to the session registry.
//
// Runs before TUI detection so the peer path can skip detection entirely: identifying the
// TUI means capturing and parsing a frame, and the socket does not care what is rendered.
func (sc *sendContext) resolvePane() error {
	if sc.opts.PeerSession != nil {
		sc.sessionPID = sc.opts.PeerSession.PID
		sc.sessionID = sc.opts.PeerSession.SessionID
		logVerbose(sc.opts.Verbose, "targeting peer-only session pid %d (%s)", sc.sessionPID, sc.opts.Target)
		return nil
	}
	logVerbose(sc.opts.Verbose, "resolving target %s", sc.opts.Target)
	if err := tmux.ValidateTarget(sc.opts.Target); err != nil {
		return err
	}

	// The pane's pid is the join key into the session registry. Failure is not fatal:
	// non-Claude TUIs have no registry entry at all, and readiness falls back to the
	// screen scrape.
	if pid, err := tmux.PanePID(sc.opts.Target); err == nil {
		sc.panePID = pid
		logVerbose(sc.opts.Verbose, "pane pid: %d", pid)
	} else {
		logVerbose(sc.opts.Verbose, "could not resolve pane pid: %v", err)
	}
	sc.resolveSessionPID()
	return nil
}

// detectProfile identifies the TUI in the pane, for the keystroke path.
func (sc *sendContext) detectProfile() error {
	prof, err := sc.detectWithRetry()
	if err != nil {
		return err
	}

	sc.prof = prof
	sc.captureFunc = func() (string, error) {
		return tmux.CapturePaneContent(sc.opts.Target)
	}
	sc.result.ProfileName = prof.Name()
	logVerbose(sc.opts.Verbose, "detected TUI: %s", prof.Name())
	return nil
}

// detectWithRetry identifies the TUI, giving a pane that is mid-render another look.
//
// Detection used to be one-shot: a single capture, and an unrecognisable frame killed the
// send outright. That is the wrong shape for something holding a deadline — a send with
// 900 seconds of budget got the pane exactly one frame to look like itself, and a busy
// pane repainting is precisely when it might not.
//
// The retry window is short rather than the full deadline, because the two failures need
// different answers. A pane mid-repaint resolves in well under a second; a pane that is
// genuinely not running an agent will never resolve, and making that case wait out a
// 900-second budget before saying so would be worse than the bug.
func (sc *sendContext) detectWithRetry() (profile.TUIProfile, error) {
	const detectGrace = 3 * time.Second

	deadline := time.Now().Add(detectGrace)
	registry := profile.NewRegistry()
	for attempt := 1; ; attempt++ {
		capture, err := tmux.CapturePaneContent(sc.opts.Target)
		if err != nil {
			return nil, fmt.Errorf("capture pane: %w", err)
		}
		if prof, _ := registry.Detect(capture); prof != nil {
			if attempt > 1 {
				logVerbose(sc.opts.Verbose, "detected TUI on attempt %d", attempt)
			}
			return prof, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("target %s: unknown TUI type (known: %s)", sc.opts.Target, strings.Join(registry.Names(), ", "))
		}
		select {
		case <-sc.ctx.Done():
			return nil, timedOutf("target %s: gave up identifying the TUI before the deadline", sc.opts.Target)
		case <-time.After(readyPollInterval):
		}
	}
}

// resolveSessionPID finds which pid owns the target pane's registry entry, once.
//
// The answer cannot change while a send is in flight — a pane does not swap the process
// running in it — but finding it can be expensive: when the pane pid is a shell rather
// than claude itself, the descendant walk reads the whole process table. Doing that per
// poll tick would mean ~1800 `ps` invocations behind a single queued self-compact.
func (sc *sendContext) resolveSessionPID() {
	if sc.panePID == 0 {
		return
	}
	sess, err := sc.sessions.ForProcess(sc.panePID)
	if err != nil {
		logVerbose(sc.opts.Verbose, "no session registry entry for pid %d: %v", sc.panePID, err)
		return
	}
	sc.sessionPID = sess.PID
	sc.sessionID = sess.SessionID
}

// lookupSession re-reads the registry entry for the target pane, or returns nil when
// there is none to be had. A nil session means "unknown", never "idle".
//
// Only the file is re-read per tick; which file to read was settled by resolveSessionPID.
func (sc *sendContext) lookupSession() *session.Session {
	if sc.sessionPID == 0 {
		return nil
	}
	sess, err := sc.sessions.ByPID(sc.sessionPID)
	if err != nil {
		logVerbose(sc.opts.Verbose, "session %d no longer readable: %v", sc.sessionPID, err)
		return nil
	}
	return sess
}

// waitUntilReady polls until the pane will accept an injected message.
func (sc *sendContext) waitUntilReady() error {
	started := time.Now()
	state, status, err := sc.waitForReady()
	sc.waited = time.Since(started)
	sc.result.TargetState = state
	sc.result.SessionStatus = status
	return err
}

// waitForReady polls until the target will accept input, or the context expires.
//
// Two signals, and both must agree, because each is blind where the other sees:
//
//   - The session registry knows a turn is in flight even when the TUI renders nothing
//     to say so — a busy session frequently looks exactly like a resting one.
//   - The scrape sees modal dialogs the registry reports as idle; the rewind menu is one,
//     and injecting into it picks a menu entry.
//
// Refusals are terminal, not something to wait out: a dialog needs a human, and polling
// until timeout would just delay the same error. Only a busy target is worth waiting for.
func (sc *sendContext) waitForReady() (profile.State, string, error) {
	ticker := time.NewTicker(readyPollInterval)
	defer ticker.Stop()

	for {
		capture, err := sc.capture()
		if err != nil {
			return profile.StateUnknown, "", fmt.Errorf("capture pane: %w", err)
		}
		obs, _ := sc.prof.Observe(capture)
		state := obs.State
		sess := sc.lookupSession()

		status := ""
		if sess != nil {
			status = sess.Describe()
		}

		// Refusals first, so an ambiguous capture degrades toward declining to inject.
		if state == profile.StateApproval || state == profile.StateModal {
			return state, status, refusedf(
				"target %s has a %s prompt open; refusing to inject "+
					"(the message would be read as the answer)", sc.opts.Target, state)
		}
		if sess != nil && sess.Blocked() {
			return state, status, refusedf(
				"target %s is waiting on input (%s); refusing to inject "+
					"(the message would be read as the answer)", sc.opts.Target, sess.WaitingFor)
		}

		// Readiness requires both pane and session signals (when a session exists) to
		// agree. Under --force, a busy target (pane processing or session busy) is
		// allowed through, while dialogs and unknown states stay blocked.
		paneReady := state.AcceptsInput() || (sc.opts.Force && state == profile.StateProcessing)
		sessionReady := sess == nil || sess.Ready() || sc.opts.Force
		if paneReady && sessionReady {
			if !state.AcceptsInput() {
				logVerbose(sc.opts.Verbose, "target pane is %s, sending anyway (--force)", state)
			} else if sess != nil && !sess.Ready() {
				logVerbose(sc.opts.Verbose, "target is %s, sending anyway (--force)", sess.Describe())
			}
			return state, status, nil
		}
		logVerbose(sc.opts.Verbose, "target not ready (pane: %s, session: %s), waiting...",
			state, describeOrUnknown(status))

		select {
		case <-sc.ctx.Done():
			return state, status, timedOutf(
				"timed out waiting for %s to become idle (pane: %s, session: %s)",
				sc.opts.Target, state, describeOrUnknown(status))
		case <-ticker.C:
		}
	}
}

func describeOrUnknown(status string) string {
	if status == "" {
		return "unknown"
	}
	return status
}

// handleTypingLull detects active typing and waits for a pause.
func (sc *sendContext) handleTypingLull() error {
	typing, err := DetectTyping(sc.captureFunc, sc.prof)
	if err != nil {
		return fmt.Errorf("detect typing: %w", err)
	}
	if typing {
		logVerbose(sc.opts.Verbose, "typing detected, waiting for lull")
		if err := WaitForLull(sc.ctx, sc.captureFunc, sc.prof, 2*time.Second); err != nil {
			return fmt.Errorf("wait for lull: %w", err)
		}
	}
	return nil
}

// capture reads the pane via captureFunc when injected (tests) or tmux directly.
func (sc *sendContext) capture() (string, error) {
	if sc.captureFunc != nil {
		return sc.captureFunc()
	}
	return tmux.CapturePaneContent(sc.opts.Target)
}

// captureAndFormat saves existing prompt content and builds the message.
func (sc *sendContext) captureAndFormat() error {
	capture, err := sc.capture()
	if err != nil {
		return fmt.Errorf("capture prompt: %w", err)
	}
	obs, _ := sc.prof.Observe(capture)
	// A captured Codex draft can be a paste placeholder. It cannot be restored from the screen.
	if _, codex := sc.prof.(*profile.Codex); codex {
		if obs.Prompt != "" || !(obs.State == profile.StateIdle || (sc.opts.Force && obs.State == profile.StateProcessing)) {
			return refusedf("target %s has a draft or no longer has an empty Codex prompt", sc.opts.Target)
		}
	}
	// A collapsed paste chip cannot be restored from the screen after clearing the prompt.
	if obs.HasPasteChip() {
		return refusedf("target %s has a paste chip in its prompt; refusing to clear an un-restorable draft", sc.opts.Target)
	}
	sc.savedObs = obs
	sc.result.SavedPrompt = obs.Prompt
	if sc.result.SavedPrompt != "" {
		logVerbose(sc.opts.Verbose, "saved prompt content: %q", format.Truncate(sc.result.SavedPrompt, 50))
	}

	sc.formatMessage()
	return nil
}

// formatMessage settles the text that will be delivered, header and all.
func (sc *sendContext) formatMessage() {
	if sc.opts.Raw {
		sc.result.MessageSent = sc.opts.Message
		return
	}
	source := sc.resolveSender()
	sc.result.MessageSent = format.FormatMessage(source, sc.opts.Target, sc.opts.Message, sc.opts.Respond)
}

// resolveSender identifies who is sending this message.
//
// Inside tmux ($TMUX_PANE set), it resolves that exact pane. Outside tmux (such as
// Claude Desktop's bash tool), it walks up the process tree to the enclosing Claude
// session instead of asking tmux for whatever pane happens to have focus.
func (sc *sendContext) resolveSender() string {
	if os.Getenv("TMUX_PANE") != "" {
		if pane, err := tmux.CurrentPane(); err == nil {
			return pane
		}
	}
	if sc.sessions != nil {
		if sess, err := sc.sessions.ForAncestor(os.Getpid()); err == nil {
			if sess.Name != "" {
				return sess.Name
			}
			return fmt.Sprintf("pid:%d", sess.PID)
		}
	}
	if os.Getenv("TMUX") != "" {
		if pane, err := tmux.CurrentPane(); err == nil {
			return pane
		}
	}
	return "unknown"
}

// injectAttempts is how many times a message is typed before the send is called failed.
const injectAttempts = 2

// injectAndVerify clears input, types the message, verifies, submits, and verifies delivery.
//
// Anything that fails after the message has been typed leaves it sitting in the target's
// prompt, where it is worse than a failed send: the next thing the user types is appended
// to a message they never wrote, and the next send saves the whole mess as "their" prompt
// content. So a failure past that point takes the buffer back to empty on its way out.
//
// A message that never showed up in the buffer is typed once more. The case is a pane
// caught mid-repaint — a turn that just ended is still drawing its last message and running
// its Stop hooks — where the keystrokes land but the capture lags behind them. Nothing was
// submitted, so typing again is safe once the first copy is cleared. A failure after Enter
// is not retried: text still showing may be a slow repaint of a message that did go, and
// sending it twice is worse than reporting it once.
func (sc *sendContext) injectAndVerify() error {
	if err := sc.clearInput(); err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		if err := sc.typeMessage(); err != nil {
			return err
		}
		err := sc.verifyAndSubmit()
		if err == nil {
			return nil
		}
		if !errors.Is(err, errNotInBuffer) || attempt >= injectAttempts {
			sc.abandonInjection()
			return err
		}
		logVerbose(sc.opts.Verbose, "attempt %d/%d: %v; clearing and typing again", attempt, injectAttempts, err)
		_, cleared, clearErr := sc.clearUntilEmpty(nil)
		if clearErr != nil {
			sc.result.SavedPrompt = ""
			return clearErr
		}
		if !cleared {
			sc.result.SavedPrompt = ""
			return err
		}
	}
}

// abandonInjection clears a message that was typed but never submitted. Best effort by
// nature — it is already running on the failure path — so problems are logged, not raised.
func (sc *sendContext) abandonInjection() {
	logVerbose(sc.opts.Verbose, "send failed after injection, clearing the stranded message")
	if _, cleared, err := sc.clearUntilEmpty(nil); err != nil {
		logVerbose(sc.opts.Verbose, "could not clear stranded message: %v", err)
	} else if !cleared {
		logVerbose(sc.opts.Verbose, "prompt still changing after %d clears; giving up", maxClearPresses)
	}
	sc.result.SavedPrompt = "" // nothing to restore on top of a buffer we just abandoned
}

// maxClearPresses bounds clearUntilEmpty. One clear step removes at least one visual
// line; twenty covers long drafts and stops an ever-changing pane from looping forever.
const maxClearPresses = 20

// clearUntilEmpty sends ClearInputKeys until the prompt reads empty or a clear step
// changes neither the prompt text nor its raw box layout. before is the observation
// ahead of the first press, or nil when unknown.
//
// Comparing the full prompt buffer (via SamePromptBuffer) instead of only trimmed text
// handles two cases at once:
//   - Claude Code's ghost suggestion text is unchanged by C-u, so the loop stops and
//     recognizes rendered text rather than real input.
//   - agy's multi-line C-u can delete a blank row without changing trimmed text, which
//     changes the raw box layout so the loop keeps clearing instead of stopping early.
func (sc *sendContext) clearUntilEmpty(before *profile.Observation) (profile.Observation, bool, error) {
	var previous profile.Observation
	hasPrevious := before != nil
	if hasPrevious {
		previous = *before
	}
	for press := 0; press < maxClearPresses; press++ {
		for _, key := range sc.prof.ClearInputKeys() {
			if err := tmux.SendKey(sc.opts.Target, key); err != nil {
				return profile.Observation{}, false, fmt.Errorf("clear input: %w", err)
			}
		}
		time.Sleep(clearSettleDelay)
		capture, err := sc.capture()
		if err != nil {
			return profile.Observation{}, false, fmt.Errorf("verify cleared: %w", err)
		}
		current, _ := sc.prof.Observe(capture)
		if current.Prompt == "" || (hasPrevious && current.SamePromptBuffer(previous)) {
			return current, true, nil
		}
		previous = current
		hasPrevious = true
	}
	return previous, false, nil
}

// clearInput empties the prompt so the message enters a clean buffer, and drops
// SavedPrompt when clearing proves the text was a TUI ghost suggestion rather than input.
func (sc *sendContext) clearInput() error {
	if sc.result.SavedPrompt == "" {
		return nil
	}
	logVerbose(sc.opts.Verbose, "clearing input")
	before := sc.savedObs
	if before.Prompt == "" {
		before.Prompt = sc.result.SavedPrompt
	}
	remaining, cleared, err := sc.clearUntilEmpty(&before)
	if err != nil {
		return err
	}
	if remaining.SamePromptBuffer(before) {
		logVerbose(sc.opts.Verbose,
			"prompt still shows %q after clearing — rendered text, not input; will not restore",
			format.Truncate(remaining.Prompt, 50))
		sc.result.SavedPrompt = ""
		return nil
	}
	if !cleared {
		return fmt.Errorf("prompt still not empty after %d clears (shows %q)",
			maxClearPresses, format.Truncate(remaining.Prompt, 50))
	}
	return nil
}

// writeText delivers text to the target pane using the delivery mode chosen by the
// target's TUI profile. Both typeMessage and restorePrompt use this single path so
// multi-line and long drafts follow the same quoting/pasting rules as new messages.
func (sc *sendContext) writeText(text string) error {
	switch sc.prof.InputMode(text) {
	case profile.InputBracketedPaste:
		logVerbose(sc.opts.Verbose, "injecting via bracketed paste (%d chars)", len(text))
		return tmux.BracketedPasteToPane(sc.opts.Target, text)
	case profile.InputPaste:
		logVerbose(sc.opts.Verbose, "injecting via paste buffer (%d chars)", len(text))
		return tmux.PasteToPane(sc.opts.Target, text)
	default:
		logVerbose(sc.opts.Verbose, "injecting via keystrokes (%d chars)", len(text))
		return tmux.SendKeys(sc.opts.Target, text, true)
	}
}

func (sc *sendContext) typeMessage() error {
	return sc.writeText(sc.result.MessageSent)
}

func (sc *sendContext) verifyAndSubmit() error {
	logVerbose(sc.opts.Verbose, "verifying message in buffer")
	if err := sc.waitForBufferVerification(); err != nil {
		return err
	}

	logVerbose(sc.opts.Verbose, "submitting")
	for _, key := range sc.prof.SubmitKeys() {
		if err := tmux.SendKey(sc.opts.Target, key); err != nil {
			return fmt.Errorf("submit: %w", err)
		}
	}
	time.Sleep(200 * time.Millisecond)

	logVerbose(sc.opts.Verbose, "verifying delivery")
	delivered, err := VerifyDelivered(sc.captureFunc, sc.result.MessageSent, sc.prof)
	if err != nil {
		return fmt.Errorf("verify delivery: %w", err)
	}
	if !delivered {
		return fmt.Errorf("message may not have been delivered (still in prompt buffer)")
	}
	return nil
}

// Attempts × interval is how long an injected message gets to appear in the prompt
// before the send is called failed. Variables, not constants, so tests can shrink it.
// Five seconds covers both repaint lag after a finished turn and async paste arrival.
var (
	bufferVerifyAttempts = 25
	bufferVerifyInterval = 200 * time.Millisecond
)

// errNotInBuffer is the buffer-verify failure: the message was injected but never showed
// up in the prompt, so nothing has been submitted. The one failure injectAndVerify retries.
var errNotInBuffer = errors.New("message not found in prompt buffer after injection")

func (sc *sendContext) waitForBufferVerification() error {
	for attempt := 0; attempt < bufferVerifyAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(bufferVerifyInterval)
		}
		found, err := VerifyInBuffer(sc.captureFunc, sc.result.MessageSent, sc.prof)
		if err != nil {
			return fmt.Errorf("verify buffer: %w", err)
		}
		if found {
			return nil
		}
		logVerbose(sc.opts.Verbose, "message not yet visible (attempt %d/%d)", attempt+1, bufferVerifyAttempts)
	}
	return errNotInBuffer
}

// restorePrompt puts back any saved prompt content using the profile's input mode.
func (sc *sendContext) restorePrompt() error {
	if sc.result.SavedPrompt == "" {
		return nil
	}
	logVerbose(sc.opts.Verbose, "restoring saved prompt content")
	if err := sc.writeText(sc.result.SavedPrompt); err != nil {
		return fmt.Errorf("restore prompt: %w", err)
	}
	sc.result.RestoredPrompt = true
	return nil
}

func logVerbose(verbose bool, fmt_ string, args ...any) {
	if verbose {
		log.Printf("[agent-msg] "+fmt_, args...)
	}
}
