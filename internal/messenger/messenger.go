package messenger

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/joshuajolley/agent-msg/internal/format"
	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// SendOptions configures a message send operation.
type SendOptions struct {
	Target  string
	Message string
	Respond bool
	DryRun  bool
	Timeout time.Duration
	Verbose bool
}

// SendResult contains the outcome of a send operation.
type SendResult struct {
	TargetState    profile.State
	ProfileName    string
	SavedPrompt    string
	MessageSent    string
	RestoredPrompt bool
}

// sendContext holds shared state across the send pipeline steps.
type sendContext struct {
	opts        SendOptions
	ctx         context.Context
	prof        profile.TUIProfile
	captureFunc CaptureFunc
	result      *SendResult
	usedPaste   bool // true when message was injected via paste-buffer
}

// Send orchestrates the full message delivery flow.
func Send(opts SendOptions) (*SendResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	sc := &sendContext{
		opts:   opts,
		ctx:    ctx,
		result: &SendResult{},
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
	return nil
}

// waitUntilReady polls until the pane is idle or typing (not processing/approval).
func (sc *sendContext) waitUntilReady() error {
	state, err := waitForReady(sc.ctx, sc.opts, sc.prof)
	if err != nil {
		return err
	}
	sc.result.TargetState = state
	return nil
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

// waitForReady polls until the pane is in idle or typing state.
func waitForReady(ctx context.Context, opts SendOptions, prof profile.TUIProfile) (profile.State, error) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		capture, err := tmux.CapturePaneContent(opts.Target)
		if err != nil {
			return profile.StateUnknown, fmt.Errorf("capture pane: %w", err)
		}
		state := prof.DetectState(capture)

		switch state {
		case profile.StateApproval:
			return state, fmt.Errorf("target pane is in approval state, refusing to inject (would accidentally approve/deny)")
		case profile.StateIdle, profile.StateTyping:
			return state, nil
		case profile.StateProcessing:
			logVerbose(opts.Verbose, "pane is processing, waiting...")
		default:
			logVerbose(opts.Verbose, "unknown state, waiting...")
		}

		select {
		case <-ctx.Done():
			return state, fmt.Errorf("timed out waiting for idle state (last state: %s)", state)
		case <-ticker.C:
			continue
		}
	}
}

func logVerbose(verbose bool, fmt_ string, args ...any) {
	if verbose {
		log.Printf("[agent-msg] "+fmt_, args...)
	}
}

