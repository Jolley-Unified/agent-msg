// Package target discovers addressable agent endpoints (tmux panes and standalone
// peer-capable sessions such as Claude Desktop), resolves target flags, and suggests
// close matches when a target does not exist.
package target

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/format"
	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// Kind distinguishes tmux-backed panes from standalone peer-only sessions.
type Kind string

const (
	KindPane    Kind = "pane"
	KindSession Kind = "session"
)

// Target describes one discovered tmux pane or standalone Claude session.
type Target struct {
	Kind      Kind   `json:"kind"`
	Address   string `json:"address"`
	TUI       string `json:"tui"`
	Session   string `json:"session"`
	Pane      string `json:"pane"`
	Prompt    string `json:"prompt,omitempty"`
	Name      string `json:"name,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	PID       int    `json:"pid,omitempty"`
	Peerable  bool   `json:"peerable"`
	Valid     bool   `json:"valid"`
}

// DiscoverOptions overrides external dependencies for tests. Zero values use live
// tmux, the default session store, and os.Stat.
type DiscoverOptions struct {
	Store        *session.Store
	ListPanes    func() ([]tmux.PaneInfo, error)
	CapturePane  func(target string) (string, error)
	SocketExists func(path string) bool
	OnCaptureErr func(address string, err error)
}

// DiscoveryResult holds all discovered targets plus any tmux listing error so callers
// can distinguish "tmux has no such pane" from "tmux itself could not be reached".
type DiscoveryResult struct {
	Targets []Target
	TmuxErr error
}

// Discover scans all tmux panes and live standalone peer-capable Claude sessions
// (such as Claude Desktop GUI sessions), deduplicating sessions already attached to a
// tmux pane.
func Discover(opts DiscoverOptions) DiscoveryResult {
	store := opts.Store
	if store == nil {
		store = session.NewStore("")
	}
	listPanes := opts.ListPanes
	if listPanes == nil {
		listPanes = tmux.ListPanes
	}
	capturePane := opts.CapturePane
	if capturePane == nil {
		capturePane = tmux.CapturePaneContent
	}
	socketExists := opts.SocketExists
	if socketExists == nil {
		socketExists = defaultSocketExists
	}

	var result DiscoveryResult
	claimedPIDs := make(map[int]bool)

	panes, err := listPanes()
	if err != nil {
		result.TmuxErr = err
	} else {
		registry := profile.NewRegistry()
		pids := make([]int, 0, len(panes))
		for _, pane := range panes {
			if pid, convErr := strconv.Atoi(pane.PID); convErr == nil {
				pids = append(pids, pid)
			}
		}
		indexed := store.Index(pids)
		for _, sess := range indexed {
			claimedPIDs[sess.PID] = true
		}

		for _, pane := range panes {
			content, capErr := capturePane(pane.Address)
			if capErr != nil {
				if opts.OnCaptureErr != nil {
					opts.OnCaptureErr(pane.Address, capErr)
				}
				continue
			}

			t := Target{
				Kind:    KindPane,
				Address: pane.Address,
				TUI:     "unknown",
				Session: "-",
				Pane:    "-",
				Prompt:  "-",
			}
			if pid, convErr := strconv.Atoi(pane.PID); convErr == nil {
				t.PID = pid
				if sess, ok := indexed[pid]; ok {
					t.Session = sess.Describe()
					t.Name = sess.Name
					t.SessionID = sess.SessionID
					t.PID = sess.PID
					t.Peerable = sess.Peerable()
				}
			}

			if detected, obs := registry.Detect(content); detected != nil {
				t.TUI = detected.Name()
				t.Pane = obs.State.String()
				t.Prompt = format.Truncate(obs.Prompt, 40)
				t.Valid = true
			} else if t.Peerable {
				t.Valid = true
			}

			result.Targets = append(result.Targets, t)
		}
	}

	// Include standalone live peerable sessions (such as Claude Desktop GUI sessions)
	// that are not already represented by a tmux pane.
	allSessions, err := store.All()
	if err == nil {
		var standalone []Target
		for _, sess := range allSessions {
			if claimedPIDs[sess.PID] || !sess.Peerable() || !socketExists(sess.MessagingSocketPath) {
				continue
			}
			tui := sess.Entrypoint
			if tui == "" {
				tui = "claude-session"
			}
			standalone = append(standalone, Target{
				Kind:      KindSession,
				Address:   fmt.Sprintf("pid:%d", sess.PID),
				TUI:       tui,
				Session:   sess.Describe(),
				Pane:      "-",
				Prompt:    format.Truncate(sess.Name, 40),
				Name:      sess.Name,
				SessionID: sess.SessionID,
				PID:       sess.PID,
				Peerable:  true,
				Valid:     true,
			})
		}
		sort.Slice(standalone, func(i, j int) bool {
			ni, nj := strings.ToLower(standalone[i].Name), strings.ToLower(standalone[j].Name)
			if ni != nj {
				return ni < nj
			}
			return standalone[i].PID < standalone[j].PID
		})
		result.Targets = append(result.Targets, standalone...)
	}

	return result
}

// ValidOnly returns only targets that agent-msg can deliver to.
func ValidOnly(targets []Target) []Target {
	out := make([]Target, 0, len(targets))
	for _, t := range targets {
		if t.Valid {
			out = append(out, t)
		}
	}
	return out
}

func defaultSocketExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
