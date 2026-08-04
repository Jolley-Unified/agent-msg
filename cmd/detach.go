package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// detachedMarker tells a re-executed child that it is already the detached copy.
//
// The alternative — stripping --detach out of os.Args before re-exec — has to know every
// spelling a flag can take (--detach, --detach=true, a bundled short form) and silently
// forks forever when it guesses wrong. An environment marker cannot be misparsed.
const detachedMarker = "AGENT_MSG_DETACHED"

// detachDefaultTimeout is the wait a detached send gets when the caller does not say.
//
// Detached sends exist to wait: the pane is usually busy, and the whole point is to hang
// around until it is not. Callers with a specific budget pass --timeout — self-compact
// waits 900s for a compaction to be accepted, the resume hook 300s, the guard 120s — and
// those numbers stay theirs. This is only the answer for a caller with no opinion.
const detachDefaultTimeout = 300

// detachedSend runs a send in the background, addressed by session id.
//
// The guard's own way of asking. It goes through the same code path as a user typing the
// command, rather than calling messenger.Send inline, because the whole reason to detach
// is that the send has to outlive this process: the hook must return so the turn can end,
// and only then can the pane it is waiting for become idle.
func detachedSend(sessionID string, timeoutSeconds int, message string) error {
	return spawnDetached([]string{
		"send",
		"--session-id", sessionID,
		"--raw",
		"--timeout", strconv.Itoa(timeoutSeconds),
		message,
	})
}

// spawnDetached re-runs this command in the background and returns immediately.
//
// One implementation, in Go, replacing the `nohup … >/dev/null 2>&1 & disown` that was
// copy-pasted into three shell scripts and had already drifted apart in all three. Setsid
// puts the child in its own session so it survives the parent's terminal going away —
// available here as the syscall even though setsid(1), the command those scripts reached
// for first, does not exist on macOS at all.
//
// The child parses `args` from scratch, so every decision the parent made has to be in
// there. Nothing carries over from this process except the environment.
func spawnDetached(args []string) error {
	exe, err := detachExecutable()
	if err != nil {
		return fmt.Errorf("locate own binary: %w", err)
	}

	child := exec.Command(exe, args...)
	child.Env = append(os.Environ(), detachedMarker+"=1")
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	// A detached send has nowhere to write: its parent is a hook that is about to exit,
	// and inheriting the hook's stdout would hold a pipe open that Claude Code waits on.
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", os.DevNull, err)
	}
	defer func() { _ = devnull.Close() }()
	child.Stdin, child.Stdout, child.Stderr = devnull, devnull, devnull

	if err := child.Start(); err != nil {
		return fmt.Errorf("detach: %w", err)
	}
	// Deliberately not waited on. The child is reparented to init when this process
	// exits, which is the entire point.
	return nil
}

// alreadyDetached reports whether this process is the background copy.
func alreadyDetached() bool { return os.Getenv(detachedMarker) != "" }

// detachExecutable is the binary a detached child should run.
//
// AGENT_MSG_BIN wins, because that is already how every hook names the binary it means:
// honouring it here keeps "which agent-msg" a single answer across the whole loop instead
// of one answer for the hooks and another for anything the binary spawns itself. It is
// also what lets a test put a recording stand-in in the path of a detached send.
func detachExecutable() (string, error) {
	if bin := os.Getenv("AGENT_MSG_BIN"); bin != "" {
		return bin, nil
	}
	return os.Executable()
}
