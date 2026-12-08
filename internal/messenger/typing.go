package messenger

import (
	"context"
	"time"

	"github.com/joshuajolley/agent-msg/internal/profile"
)

// DetectTyping returns true if the prompt content changed between two captures
// spaced 200ms apart. This indicates someone is actively typing.
func DetectTyping(capture CaptureFunc, p profile.TUIProfile) (bool, error) {
	first, err := capture()
	if err != nil {
		return false, err
	}

	time.Sleep(200 * time.Millisecond)

	second, err := capture()
	if err != nil {
		return false, err
	}

	firstObs, _ := p.Observe(first)
	secondObs, _ := p.Observe(second)
	return firstObs.Prompt != secondObs.Prompt, nil
}

// WaitForLull polls capture at 200ms intervals until prompt content has been
// stable for at least threshold duration. Returns nil on stability, or the
// context error if ctx expires first.
func WaitForLull(ctx context.Context, capture CaptureFunc, p profile.TUIProfile, threshold time.Duration) error {
	initial, err := capture()
	if err != nil {
		return err
	}
	initialObs, _ := p.Observe(initial)
	lastContent := initialObs.Prompt
	stableSince := time.Now()

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			raw, err := capture()
			if err != nil {
				return err
			}
			obs, _ := p.Observe(raw)
			if obs.Prompt != lastContent {
				lastContent = obs.Prompt
				stableSince = time.Now()
			} else if time.Since(stableSince) >= threshold {
				return nil
			}
		}
	}
}
