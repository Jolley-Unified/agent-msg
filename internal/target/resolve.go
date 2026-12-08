package target

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

// ResolveRequest describes how the caller named a target.
type ResolveRequest struct {
	Target      string
	Self        bool
	PID         int
	SessionID   string
	RequirePane bool

	// Overridable dependencies for tests. Zero values use live tmux and default store.
	Store        *session.Store
	DiscoverOpts DiscoverOptions
	PanePID      func(target string) (int, error)
	PaneForPID   func(pid int) (string, error)
	CurrentPane  func() (string, error)
}

// Resolved is a target settled to either a tmux pane or a standalone peer-only session.
type Resolved struct {
	Pane        string
	PeerSession *session.Session
	Label       string
}

// NotFoundError reports a missing target along with any close valid matches.
type NotFoundError struct {
	Query       string
	Suggestions []Target
}

func (e *NotFoundError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "target %q not found.", e.Query)
	if len(e.Suggestions) > 0 {
		b.WriteString(" Did you mean:\n")
		for _, s := range e.Suggestions {
			fmt.Fprintf(&b, "  %s\n", FormatSuggestion(s))
		}
		b.WriteString("Run 'agent-msg list --valid' to see all targets.")
	} else {
		b.WriteString("\nRun 'agent-msg list --valid' to see available targets.")
	}
	return b.String()
}

// Resolve turns --target, --self, --pid, or --session-id into either a tmux pane or a
// standalone peer-capable Claude session (such as Claude Desktop).
//
// Valid tmux targets pay zero extra discovery cost: PanePID succeeds and returns
// immediately. Discovery and closest-match ranking run only when tmux does not recognize
// the target.
func Resolve(req ResolveRequest) (*Resolved, error) {
	store := req.Store
	if store == nil {
		store = session.NewStore("")
	}
	panePID := req.PanePID
	if panePID == nil {
		panePID = tmux.PanePID
	}
	paneForPID := req.PaneForPID
	if paneForPID == nil {
		paneForPID = tmux.PaneForPID
	}
	currentPane := req.CurrentPane
	if currentPane == nil {
		currentPane = tmux.CurrentPane
	}

	switch {
	case req.SessionID != "":
		sess, err := store.BySessionID(req.SessionID)
		if err != nil {
			return nil, fmt.Errorf("--session-id %s: %w", req.SessionID, err)
		}
		return resolveSession(sess, req.RequirePane, paneForPID, "--session-id "+req.SessionID)

	case req.Self:
		if os.Getenv("TMUX_PANE") == "" && !req.RequirePane {
			if sess, err := store.ForAncestor(os.Getpid()); err == nil && sess.Peerable() {
				return &Resolved{PeerSession: sess, Label: sessionLabel(sess)}, nil
			}
		}
		own, err := currentPane()
		if err != nil {
			return nil, fmt.Errorf("--self: %w", err)
		}
		return &Resolved{Pane: own, Label: own}, nil

	case req.PID != 0:
		return resolvePID(req.PID, req.RequirePane, store, paneForPID, "--pid")

	case req.Target == "":
		return nil, fmt.Errorf("a target is required: pass --target, --self, --pid, or --session-id")
	}

	// Explicit "pid:<N>" addressing (printed by `agent-msg list` for desktop sessions).
	if rawPID, ok := strings.CutPrefix(req.Target, "pid:"); ok {
		pid, err := strconv.Atoi(rawPID)
		if err != nil || pid <= 0 {
			return nil, fmt.Errorf("invalid pid target %q", req.Target)
		}
		return resolvePID(pid, req.RequirePane, store, paneForPID, req.Target)
	}

	// Fast path for valid tmux targets: no whitespace and tmux recognizes the pane.
	if !strings.ContainsAny(req.Target, " \t\n") {
		if _, err := panePID(req.Target); err == nil {
			return &Resolved{Pane: req.Target, Label: req.Target}, nil
		}
	}

	// Miss path: check exact match against live Claude session names or IDs (which
	// covers Claude Desktop GUI sessions like "Orchestration" or "VR Panes").
	if resolved, err, handled := resolveBySessionName(req.Target, req.RequirePane, store, paneForPID); handled {
		return resolved, err
	}

	// Not a tmux pane and not an exact session name: discover all valid targets and
	// suggest close matches.
	discOpts := req.DiscoverOpts
	if discOpts.Store == nil {
		discOpts.Store = store
	}
	disc := Discover(discOpts)
	if disc.TmuxErr != nil {
		return nil, fmt.Errorf("tmux unavailable (%w); target %q did not match any standalone session", disc.TmuxErr, req.Target)
	}

	return nil, &NotFoundError{
		Query:       req.Target,
		Suggestions: Suggest(req.Target, disc.Targets),
	}
}

func resolvePID(pid int, requirePane bool, store *session.Store, paneForPID func(int) (string, error), prefix string) (*Resolved, error) {
	if pane, err := paneForPID(pid); err == nil {
		return &Resolved{Pane: pane, Label: pane}, nil
	} else if requirePane {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	sess, err := store.ByPID(pid)
	if err != nil {
		return nil, fmt.Errorf("%s: no tmux pane or live Claude session for pid %d", prefix, pid)
	}
	if !sess.Peerable() {
		return nil, fmt.Errorf("%s: session %d (%s) has no tmux pane and no peer socket", prefix, pid, sessionLabel(sess))
	}
	return &Resolved{PeerSession: sess, Label: sessionLabel(sess)}, nil
}

func resolveSession(sess *session.Session, requirePane bool, paneForPID func(int) (string, error), prefix string) (*Resolved, error) {
	if pane, err := paneForPID(sess.PID); err == nil {
		return &Resolved{Pane: pane, Label: pane}, nil
	} else if requirePane {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	if !sess.Peerable() {
		return nil, fmt.Errorf("%s: session %s has no tmux pane and no peer socket", prefix, sessionLabel(sess))
	}
	return &Resolved{PeerSession: sess, Label: sessionLabel(sess)}, nil
}

func resolveBySessionName(query string, requirePane bool, store *session.Store, paneForPID func(int) (string, error)) (*Resolved, error, bool) {
	sessions, err := store.All()
	if err != nil {
		return nil, nil, false
	}

	var matched []*session.Session
	for _, sess := range sessions {
		if strings.EqualFold(sess.Name, query) || sess.SessionID == query {
			matched = append(matched, sess)
		}
	}
	if len(matched) == 0 {
		return nil, nil, false
	}
	if len(matched) > 1 {
		var lines []string
		for _, sess := range matched {
			lines = append(lines, fmt.Sprintf("  pid:%d  (%s, %s)  %q", sess.PID, sess.Entrypoint, sess.Describe(), sess.Name))
		}
		return nil, fmt.Errorf("target %q matches %d live sessions; address one by pid:\n%s",
			query, len(matched), strings.Join(lines, "\n")), true
	}

	sess := matched[0]
	resolved, err := resolveSession(sess, requirePane, paneForPID, fmt.Sprintf("target %q", query))
	return resolved, err, true
}

func sessionLabel(sess *session.Session) string {
	if sess.Name != "" {
		return sess.Name
	}
	return fmt.Sprintf("pid:%d", sess.PID)
}
