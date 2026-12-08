package tmux

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Key constants for tmux key names.
const (
	KeyEscape = "Escape"
	KeyEnter  = "Enter"
	// KeyClearLine empties an input buffer without any modal side effect, which is what
	// makes it the right way to clear a prompt — see ClaudeCode.ClearInputKeys.
	KeyClearLine = "C-u"
	// KeyUp and KeyDown move a dialog's selection cursor. Claude Code's pickers clamp at
	// both ends rather than wrapping, so a caller counts its own steps.
	KeyUp   = "Up"
	KeyDown = "Down"
)

// PaneInfo holds metadata about a tmux pane.
type PaneInfo struct {
	Address string // session:window.pane
	Session string
	Window  string
	Pane    string
	Command string
	PID     string
}

// CapturePaneContent returns the visible text content of a tmux pane.
func CapturePaneContent(target string) (string, error) {
	out, err := DefaultExecutor.Run("capture-pane", "-p", "-t", target)
	if err != nil {
		return "", fmt.Errorf("capture-pane %s: %w", target, err)
	}
	return out, nil
}

// SendKeys sends text to a tmux pane. If literal is true, uses -l flag
// to prevent tmux from interpreting key names.
func SendKeys(target, text string, literal bool) error {
	args := []string{"send-keys", "-t", target}
	if literal {
		args = append(args, "-l")
	}
	args = append(args, text)
	_, err := DefaultExecutor.Run(args...)
	if err != nil {
		return fmt.Errorf("send-keys to %s: %w", target, err)
	}
	return nil
}

// SendKey sends a single named key (Enter, Escape, etc.) to a tmux pane.
func SendKey(target, key string) error {
	_, err := DefaultExecutor.Run("send-keys", "-t", target, key)
	if err != nil {
		return fmt.Errorf("send-key %s to %s: %w", key, target, err)
	}
	return nil
}

// ListPanes returns info about all panes across all tmux sessions.
func ListPanes() ([]PaneInfo, error) {
	format := "#{session_name}:#{window_index}.#{pane_index}\t#{session_name}\t#{window_index}\t#{pane_index}\t#{pane_width}\t#{pane_height}\t#{pane_current_command}\t#{pane_pid}"
	out, err := DefaultExecutor.Run("list-panes", "-a", "-F", format)
	if err != nil {
		return nil, fmt.Errorf("list-panes: %w", err)
	}
	return parsePaneList(out), nil
}

func parsePaneList(output string) []PaneInfo {
	if output == "" {
		return nil
	}
	var panes []PaneInfo
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 8 {
			continue
		}
		panes = append(panes, PaneInfo{
			Address: fields[0],
			Session: fields[1],
			Window:  fields[2],
			Pane:    fields[3],
			Command: fields[6],
			PID:     fields[7],
		})
	}
	return panes
}

// PasteToPane injects text into a pane via a named tmux paste buffer ("agent-msg")
// without bracketed paste escapes. Using a named buffer with -d avoids touching the
// user's clipboard.
func PasteToPane(target, text string) error {
	return pasteToPane(target, text, false)
}

// BracketedPasteToPane injects text wrapped in terminal bracketed paste escapes (-p),
// so TUIs that submit on raw newlines keep embedded newlines as literal text.
func BracketedPasteToPane(target, text string) error {
	return pasteToPane(target, text, true)
}

func pasteToPane(target, text string, bracketed bool) error {
	if _, err := DefaultExecutor.Run("set-buffer", "-b", "agent-msg", "--", text); err != nil {
		return fmt.Errorf("set-buffer: %w", err)
	}
	args := []string{"paste-buffer", "-b", "agent-msg", "-t", target, "-d"}
	if bracketed {
		args = append(args, "-p")
	}
	if _, err := DefaultExecutor.Run(args...); err != nil {
		return fmt.Errorf("paste-buffer to %s: %w", target, err)
	}
	return nil
}

// paneAddressFormat is the session:window.pane form used as a target everywhere.
const paneAddressFormat = "#{session_name}:#{window_index}.#{pane_index}"

// CurrentPane returns the address of the pane where this process is running.
//
// Resolution goes through $TMUX_PANE, which tmux exports into every pane's environment
// and which names this pane specifically. Asking tmux without a target instead resolves
// via the attached client, which answers with whatever pane the user is looking at —
// a different pane whenever the caller is running unattended.
func CurrentPane() (string, error) {
	if paneID := os.Getenv("TMUX_PANE"); paneID != "" {
		out, err := DefaultExecutor.Run("display-message", "-t", paneID, "-p", paneAddressFormat)
		if err == nil {
			return out, nil
		}
	}
	out, err := DefaultExecutor.Run("display-message", "-p", paneAddressFormat)
	if err != nil {
		return "", fmt.Errorf("current pane: %w", err)
	}
	return out, nil
}

// maxAncestry bounds the walk up from a pid. A wrapper is one or two shells deep;
// the bound only guards against a malformed process table looping.
const maxAncestry = 8

// PaneForPID returns the address of the pane running a given process.
//
// The reverse of PanePID, for callers that know an agent pid — from the session
// registry, or from being its child — but not where it is displayed. When an agent
// was started from a shell, as claude-tmux-resume does, the pane's process is an
// ancestor rather than the pid itself, so the walk climbs until it meets a pane. It
// stops at another agent process (claude or agy): a session that one started belongs
// to no pane, and resolving it to the parent's pane would type into the wrong
// conversation.
func PaneForPID(pid int) (string, error) {
	panes, err := ListPanes()
	if err != nil {
		return "", err
	}
	processes, err := readProcesses()
	if err != nil {
		return "", fmt.Errorf("read process table: %w", err)
	}
	if address, found := paneInAncestry(pid, panesByPID(panes), processes); found {
		return address, nil
	}
	return "", fmt.Errorf("no tmux pane is running pid %d or a shell that started it", pid)
}

func panesByPID(panes []PaneInfo) map[int]string {
	addresses := make(map[int]string, len(panes))
	for _, pane := range panes {
		if pid, err := strconv.Atoi(pane.PID); err == nil {
			addresses[pid] = pane.Address
		}
	}
	return addresses
}

func paneInAncestry(pid int, panes map[int]string, processes map[int]process) (string, bool) {
	for step := 0; step < maxAncestry && pid > 1; step++ {
		if address, found := panes[pid]; found {
			return address, true
		}
		pid = processes[pid].parent
		if processes[pid].isAgent() {
			return "", false
		}
	}
	return "", false
}

// PanePID returns the pid of the process tmux launched in a pane.
//
// This is the join key into Claude Code's session registry: when claude is the pane's
// own process, this is claude's pid exactly.
func PanePID(target string) (int, error) {
	out, err := DefaultExecutor.Run("display-message", "-t", target, "-p", "#{pane_pid}")
	if err != nil {
		return 0, fmt.Errorf("pane pid for %s: %w", target, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("pane pid for %s: unexpected value %q", target, out)
	}
	return pid, nil
}
