package messenger

import (
	"context"
	"fmt"
	"log"
	"strings"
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

// Send orchestrates the full message delivery flow.
func Send(opts SendOptions) (*SendResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	result := &SendResult{}

	// Step 1: Resolve target
	logVerbose(opts.Verbose, "resolving target %s", opts.Target)
	if err := tmux.ResolveTarget(opts.Target); err != nil {
		return nil, fmt.Errorf("resolve target: %w", err)
	}

	// Step 2: Detect TUI type
	capture, err := tmux.CapturePaneContent(opts.Target)
	if err != nil {
		return nil, fmt.Errorf("capture pane: %w", err)
	}
	reg := profile.NewRegistry()
	prof := reg.Detect(capture)
	if prof == nil {
		return nil, fmt.Errorf("target %s: unknown TUI type (not Claude Code, Codex, etc.)", opts.Target)
	}
	result.ProfileName = prof.Name()
	logVerbose(opts.Verbose, "detected TUI: %s", prof.Name())

	// Step 3: Check state + wait for idle
	state, err := waitForReady(ctx, opts, prof)
	if err != nil {
		return nil, err
	}
	result.TargetState = state

	// Step 4: Detect typing + wait for lull
	captureFunc := func() (string, error) {
		return tmux.CapturePaneContent(opts.Target)
	}
	typing, err := DetectTyping(captureFunc, prof)
	if err != nil {
		return nil, fmt.Errorf("detect typing: %w", err)
	}
	if typing {
		logVerbose(opts.Verbose, "typing detected, waiting for lull")
		if err := WaitForLull(ctx, captureFunc, prof, 2*time.Second); err != nil {
			return nil, fmt.Errorf("wait for lull: %w", err)
		}
	}

	// Step 5: Capture prompt content
	capture, err = tmux.CapturePaneContent(opts.Target)
	if err != nil {
		return nil, fmt.Errorf("capture prompt: %w", err)
	}
	savedPrompt := prof.ParsePromptContent(capture)
	result.SavedPrompt = savedPrompt
	if savedPrompt != "" {
		logVerbose(opts.Verbose, "saved prompt content: %q", truncate(savedPrompt, 50))
	}

	// Step 6: Format message
	source, err := tmux.CurrentPane()
	if err != nil {
		source = "unknown"
	}
	fullMessage := format.FormatMessage(source, opts.Target, opts.Message, opts.Respond)
	result.MessageSent = fullMessage

	// Dry run: report plan and exit
	if opts.DryRun {
		return result, nil
	}

	// Step 7: Clear input
	if savedPrompt != "" {
		logVerbose(opts.Verbose, "clearing input")
		for _, key := range prof.ClearInputKeys() {
			if err := tmux.SendKey(opts.Target, key); err != nil {
				return nil, fmt.Errorf("clear input: %w", err)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Step 8: Inject message
	logVerbose(opts.Verbose, "injecting message (%d chars)", len(fullMessage))
	if len(fullMessage) > 500 {
		log.Printf("warning: message exceeds 500 chars (%d), may be truncated by tmux", len(fullMessage))
	}
	if err := tmux.SendKeys(opts.Target, fullMessage, true); err != nil {
		return nil, fmt.Errorf("inject message: %w", err)
	}

	// Step 9: Verify in buffer (retry up to 5 times with 200ms intervals)
	logVerbose(opts.Verbose, "verifying message in buffer")
	var found bool
	for attempt := 0; attempt < 5; attempt++ {
		time.Sleep(200 * time.Millisecond)
		found, err = VerifyInBuffer(captureFunc, opts.Message, prof)
		if err != nil {
			return nil, fmt.Errorf("verify buffer: %w", err)
		}
		if found {
			break
		}
		logVerbose(opts.Verbose, "message not yet visible (attempt %d/5)", attempt+1)
	}
	if !found {
		return nil, fmt.Errorf("message not found in prompt buffer after injection")
	}

	// Step 10: Submit
	logVerbose(opts.Verbose, "submitting")
	for _, key := range prof.SubmitKeys() {
		if err := tmux.SendKey(opts.Target, key); err != nil {
			return nil, fmt.Errorf("submit: %w", err)
		}
	}
	time.Sleep(200 * time.Millisecond)

	// Step 11: Verify delivery
	logVerbose(opts.Verbose, "verifying delivery")
	delivered, err := VerifyDelivered(captureFunc, fullMessage, prof)
	if err != nil {
		return nil, fmt.Errorf("verify delivery: %w", err)
	}
	if !delivered {
		return nil, fmt.Errorf("message may not have been delivered (still in prompt buffer)")
	}

	// Step 12: Restore saved prompt
	if savedPrompt != "" {
		logVerbose(opts.Verbose, "restoring saved prompt content")
		if err := tmux.SendKeys(opts.Target, savedPrompt, true); err != nil {
			return nil, fmt.Errorf("restore prompt: %w", err)
		}
		result.RestoredPrompt = true
	}

	logVerbose(opts.Verbose, "message delivered successfully")
	return result, nil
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

func logVerbose(verbose bool, format string, args ...any) {
	if verbose {
		log.Printf("[agent-msg] "+format, args...)
	}
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
