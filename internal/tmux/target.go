package tmux

import (
	"fmt"
	"strings"
)

// ValidateTarget checks that a tmux target string is plausible.
// Accepts formats: session:window.pane, session:window, session
func ValidateTarget(target string) error {
	if target == "" {
		return fmt.Errorf("target cannot be empty")
	}
	if strings.ContainsAny(target, " \t\n") {
		return fmt.Errorf("target %q contains whitespace", target)
	}
	return nil
}

// ResolveTarget verifies a target pane exists by attempting to query it.
func ResolveTarget(target string) error {
	if err := ValidateTarget(target); err != nil {
		return err
	}
	_, err := DefaultExecutor.Run("display-message", "-t", target, "-p", "#{pane_id}")
	if err != nil {
		return fmt.Errorf("target %s not found: %w", target, err)
	}
	return nil
}
