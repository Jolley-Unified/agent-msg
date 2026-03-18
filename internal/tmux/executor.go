package tmux

import (
	"os/exec"
	"strings"
)

// Executor runs tmux commands. Interface enables mocking in tests.
type Executor interface {
	Run(args ...string) (string, error)
}

// RealExecutor runs actual tmux commands.
type RealExecutor struct{}

func (r *RealExecutor) Run(args ...string) (string, error) {
	cmd := exec.Command("tmux", args...)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\n"), err
}

// DefaultExecutor is the package-level executor used by all functions.
var DefaultExecutor Executor = &RealExecutor{}
