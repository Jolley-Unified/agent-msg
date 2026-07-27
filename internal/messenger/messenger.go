package messenger

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/joshuajolley/agent-msg/internal/format"
	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// readyPollInterval is how often the target's state is re-checked while waiting.
const readyPollInterval = 500 * time.Millisecond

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

	// SessionDir overrides the Claude Code session registry location. Empty means the
	// real one; tests point it at a fixture directory.
	SessionDir string
}

// SendResult contains the outcome of a send operation.
type SendResult struct {
	TargetState    profile.State
	SessionStatus  string // as reported by the session registry, "" when unknown
	ProfileName    string
	SavedPrompt    string
	MessageSent    string
	RestoredPrompt bool
	WaitedFor      time.Duration
}

// sendContext holds shared state across the send pipeline steps.
type sendContext struct {
	opts        SendOptions
	ctx         context.Context
	prof        profile.TUIProfile
	captureFunc CaptureFunc
	result      *SendResult
	usedPaste   bool // true when message was injected via paste-buffer
	sessions    *session.Store
	panePID     int // 0 when the pane's pid could not be resolved
}

// Send orchestrates the full message delivery flow.
func Send(opts SendOptions) (*SendResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	sc := &sendContext{
		opts:     opts,
		ctx:      ctx,
		result:   &SendResult{},
		sessions: session.NewStore(opts.SessionDir),
	}

	if err := sc.resolveAndDetect(); err != nil {
		return nil, err
	}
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

// resolveAndDetect validates the target pane exists and identifies the TUI type.
// capture-pane itself fails if the target doesn't exist, so no separate resolve needed.
func (sc *sendContext) resolveAndDetect() error {
	logVerbose(sc.opts.Verbose, "resolving target %s", sc.opts.Target)
	if err := tmux.ValidateTarget(sc.opts.Target); err != nil {
		return err
	}

	capture, err := tmux.CapturePaneContent(sc.opts.Target)
	if err != nil {
		return fmt.Errorf("capture pane: %w", err)
	}
	prof := profile.NewRegistry().Detect(capture)
	if prof == nil {
		return fmt.Errorf("target %s: unknown TUI type (not Claude Code, Codex, etc.)", sc.opts.Target)
	}

	sc.prof = prof
	sc.captureFunc = func() (string, error) {
		return tmux.CapturePaneContent(sc.opts.Target)
	}
	sc.result.ProfileName = prof.Name()
	logVerbose(sc.opts.Verbose, "detected TUI: %s", prof.Name())

	// The pane's pid is the join key into the session registry. Failure is not fatal:
	// non-Claude TUIs have no registry entry at all, and readiness falls back to the
	// screen scrape.
	if pid, err := tmux.PanePID(sc.opts.Target); err == nil {
		sc.panePID = pid
		logVerbose(sc.opts.Verbose, "pane pid: %d", pid)
	} else {
		logVerbose(sc.opts.Verbose, "could not resolve pane pid: %v", err)
	}
	return nil
}

// lookupSession returns the registry entry for the target pane, or nil when there isn't
// one to be had. A nil session means "unknown", never "idle".
func (sc *sendContext) lookupSession() *session.Session {
	if sc.panePID == 0 {
		return nil
	}
	sess, err := sc.sessions.ForProcess(sc.panePID)
	if err != nil {
		logVerbose(sc.opts.Verbose, "no session registry entry for pid %d: %v", sc.panePID, err)
		return nil
	}
	return sess
}

// waitUntilReady polls until the pane will accept an injected message.
func (sc *sendContext) waitUntilReady() error {
	started := time.Now()
	state, status, err := sc.waitForReady()
	sc.result.WaitedFor = time.Since(started)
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
		capture, err := tmux.CapturePaneContent(sc.opts.Target)
		if err != nil {
			return profile.StateUnknown, "", fmt.Errorf("capture pane: %w", err)
		}
		state := sc.prof.DetectState(capture)
		sess := sc.lookupSession()

		status := ""
		if sess != nil {
			status = sess.Describe()
		}

		switch state {
		case profile.StateApproval:
			return state, status, fmt.Errorf(
				"target %s is showing an approval prompt; refusing to inject "+
					"(the message would be read as the approve/deny answer)", sc.opts.Target)
		case profile.StateModal:
			return state, status, fmt.Errorf(
				"target %s has a dialog open; refusing to inject "+
					"(the message would be read as the answer)", sc.opts.Target)
		}

		if sess != nil {
			if sess.Blocked() {
				return state, status, fmt.Errorf(
					"target %s is waiting on input (%s); refusing to inject "+
						"(the message would be read as the answer)", sc.opts.Target, sess.WaitingFor)
			}
			if sess.Ready() && state.AcceptsInput() {
				return state, status, nil
			}
			if sc.opts.Force && state.AcceptsInput() {
				logVerbose(sc.opts.Verbose, "target is %s, sending anyway (--force)", sess.Describe())
				return state, status, nil
			}
			logVerbose(sc.opts.Verbose, "target is %s, waiting...", sess.Describe())
		} else {
			// No registry entry: a non-Claude TUI, or a session that has not written one
			// yet. The scrape is all there is, so require it to look unambiguously ready.
			if state.AcceptsInput() {
				return state, status, nil
			}
			logVerbose(sc.opts.Verbose, "pane is %s, waiting...", state)
		}

		select {
		case <-sc.ctx.Done():
			return state, status, fmt.Errorf(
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

// captureAndFormat saves existing prompt content and builds the message.
func (sc *sendContext) captureAndFormat() error {
	capture, err := tmux.CapturePaneContent(sc.opts.Target)
	if err != nil {
		return fmt.Errorf("capture prompt: %w", err)
	}
	sc.result.SavedPrompt = sc.prof.ParsePromptContent(capture)
	if sc.result.SavedPrompt != "" {
		logVerbose(sc.opts.Verbose, "saved prompt content: %q", format.Truncate(sc.result.SavedPrompt, 50))
	}

	if sc.opts.Raw {
		sc.result.MessageSent = sc.opts.Message
		return nil
	}
	source, err := tmux.CurrentPane()
	if err != nil {
		source = "unknown"
	}
	sc.result.MessageSent = format.FormatMessage(source, sc.opts.Target, sc.opts.Message, sc.opts.Respond)
	return nil
}

// injectAndVerify clears input, types the message, verifies, submits, and verifies delivery.
func (sc *sendContext) injectAndVerify() error {
	if err := sc.clearInput(); err != nil {
		return err
	}
	if err := sc.typeMessage(); err != nil {
		return err
	}
	if err := sc.verifyAndSubmit(); err != nil {
		return err
	}
	return nil
}

func (sc *sendContext) clearInput() error {
	if sc.result.SavedPrompt == "" {
		return nil
	}
	logVerbose(sc.opts.Verbose, "clearing input")
	for _, key := range sc.prof.ClearInputKeys() {
		if err := tmux.SendKey(sc.opts.Target, key); err != nil {
			return fmt.Errorf("clear input: %w", err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	return nil
}

const pasteThreshold = 500

func (sc *sendContext) typeMessage() error {
	msg := sc.result.MessageSent
	logVerbose(sc.opts.Verbose, "injecting message (%d chars)", len(msg))
	if len(msg) > pasteThreshold {
		logVerbose(sc.opts.Verbose, "using paste buffer (message exceeds %d chars)", pasteThreshold)
		sc.usedPaste = true
		return tmux.PasteToPane(sc.opts.Target, msg)
	}
	return tmux.SendKeys(sc.opts.Target, msg, true)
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
	var delivered bool
	var err error
	if sc.usedPaste {
		delivered, err = VerifyPasteDelivered(sc.captureFunc, sc.prof)
	} else {
		delivered, err = VerifyDelivered(sc.captureFunc, sc.result.MessageSent, sc.prof)
	}
	if err != nil {
		return fmt.Errorf("verify delivery: %w", err)
	}
	if !delivered {
		return fmt.Errorf("message may not have been delivered (still in prompt buffer)")
	}
	return nil
}

const (
	bufferVerifyAttempts  = 5
	bufferVerifyInterval  = 200 * time.Millisecond
	pasteVerifyAttempts   = 15
	pasteVerifyInterval   = 300 * time.Millisecond
)

func (sc *sendContext) waitForBufferVerification() error {
	attempts := bufferVerifyAttempts
	interval := bufferVerifyInterval
	if sc.usedPaste {
		attempts = pasteVerifyAttempts
		interval = pasteVerifyInterval
	}

	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			time.Sleep(interval)
		}
		var found bool
		var err error
		if sc.usedPaste {
			found, err = VerifyPasteInBuffer(sc.captureFunc, sc.prof)
		} else {
			found, err = VerifyInBuffer(sc.captureFunc, sc.opts.Message, sc.prof)
		}
		if err != nil {
			return fmt.Errorf("verify buffer: %w", err)
		}
		if found {
			return nil
		}
		logVerbose(sc.opts.Verbose, "message not yet visible (attempt %d/%d)", attempt+1, attempts)
	}
	return fmt.Errorf("message not found in prompt buffer after injection")
}

// restorePrompt re-types the saved prompt content if any was captured.
func (sc *sendContext) restorePrompt() error {
	if sc.result.SavedPrompt == "" {
		return nil
	}
	logVerbose(sc.opts.Verbose, "restoring saved prompt content")
	if err := tmux.SendKeys(sc.opts.Target, sc.result.SavedPrompt, true); err != nil {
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

