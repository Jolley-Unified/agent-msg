package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/joshuajolley/agent-msg/internal/eventlog"
	"github.com/joshuajolley/agent-msg/internal/guard"
	"github.com/joshuajolley/agent-msg/internal/messenger"
	"github.com/joshuajolley/agent-msg/internal/sidecar"
	"github.com/joshuajolley/agent-msg/internal/tmux"
	"github.com/spf13/cobra"
)

// hookPayload is the part of Claude Code's hook stdin this cares about.
type hookPayload struct {
	SessionID string `json:"session_id"`
}

func newGuardCmd() *cobra.Command {
	var (
		threshold     int
		cooldown      int
		requestTTL    int
		complianceTTL int
		ctxDir        string
		handoffDir    string
		hintPID       int
		sendTimeout   int
		dryRun        bool
	)

	cmd := &cobra.Command{
		Use:   "guard",
		Short: "Decide whether this session should hand off and compact",
		Long: `Read a Stop hook payload on stdin and decide whether to ask the session to hand off.

Every evaluation is recorded to the event log with its outcome and the reason for it —
fired, below-threshold, stale-sidecar, or which suppression applied. That is the point:
"the guard decided not to" and "the guard never ran" used to be indistinguishable.

The decision is about whether a request is already outstanding, not how many times this
session has been asked. Counting asks disarms the session that is complying slowly, which
is precisely backwards.

Exit status is always 0. A hook that fails must not break the turn it is observing.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			g := &guardRun{
				threshold:     threshold,
				cooldown:      time.Duration(cooldown) * time.Second,
				requestTTL:    time.Duration(requestTTL) * time.Second,
				complianceTTL: time.Duration(complianceTTL) * time.Second,
				ctxDir:        ctxDir,
				handoffDir:    handoffDir,
				sendTimeout:   sendTimeout,
				hintPID:       hintPID,
				dryRun:        dryRun,
				stdin:         cmd.InOrStdin(),
			}
			g.run()
			return nil
		},
	}

	cmd.Flags().IntVar(&threshold, "threshold", envInt("AGENT_MSG_CTX_THRESHOLD", 33),
		"context percentage that triggers a handoff")
	cmd.Flags().IntVar(&cooldown, "cooldown", envInt("AGENT_MSG_CTX_COOLDOWN", 300),
		"seconds before the same session can be asked again")
	cmd.Flags().IntVar(&requestTTL, "request-ttl", envInt("AGENT_MSG_CTX_REQUEST_TTL", 900),
		"seconds an unanswered request suppresses the next one")
	cmd.Flags().IntVar(&complianceTTL, "compliance-ttl", envInt("AGENT_MSG_CTX_COMPLIANCE_TTL", 3600),
		"seconds to wait for a compaction once the handoff has been written")
	cmd.Flags().IntVar(&sendTimeout, "send-timeout", envInt("AGENT_MSG_CTX_SEND_TIMEOUT", 120),
		"seconds the detached request waits for the pane")
	cmd.Flags().StringVar(&ctxDir, "ctx-dir", "", "sidecar and guard-state directory (default ~/.claude/.ctx)")
	cmd.Flags().StringVar(&handoffDir, "handoff-dir", "", "handoff directory (default ~/.claude/handoffs)")
	cmd.Flags().IntVar(&hintPID, "pid", 0, "the claude process id, as a resolution hint (default: parent process)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "decide and record, but do not send")

	return cmd
}

// guardRun is one evaluation.
type guardRun struct {
	threshold     int
	cooldown      time.Duration
	requestTTL    time.Duration
	complianceTTL time.Duration
	ctxDir        string
	handoffDir    string
	sendTimeout   int
	hintPID       int
	dryRun        bool
	stdin         io.Reader
}

func (g *guardRun) run() {
	sessionID := g.readSessionID()
	if sessionID == "" {
		// Nothing identifies this turn, and identity is not something to guess at.
		return
	}
	if g.ctxDir == "" {
		g.ctxDir = sidecar.DefaultDir()
	}
	if g.handoffDir == "" {
		g.handoffDir = defaultHandoffDir()
	}

	// The hint is the claude process, which the hook knows and this does not: a hook runs
	// as claude's child, but `agent-msg guard` runs as the *hook's* child, so its own
	// parent is a shell. Without --pid the fast path would miss on every single turn and
	// fall back to scanning the whole directory.
	hint := g.hintPID
	if hint == 0 {
		hint = os.Getppid()
	}
	res, err := sidecar.NewStore(g.ctxDir).Resolve(sessionID, hint)
	if err != nil {
		// No sidecar is ordinary — a session that has not rendered a statusline yet has
		// none — and there is no percentage to judge, so there is nothing to record but
		// the fact that we looked.
		if !errors.Is(err, sidecar.ErrNoSidecar) {
			eventlog.Append(eventlog.Event{
				Kind: eventlog.KindGuard, Outcome: guard.OutcomeNoSidecar,
				Session: sessionID, Error: err.Error(),
			})
		}
		return
	}

	handoff := guard.HandoffPath(g.handoffDir, sessionID)
	statePath := guard.StatePath(g.ctxDir, sessionID)
	state := guard.LoadState(statePath)

	inputs := guard.Inputs{
		Now:            time.Now(),
		Pct:            int(res.UsedPercentage),
		Threshold:      g.threshold,
		SidecarAlive:   res.Alive,
		LastFired:      state.LastFired,
		HandoffWritten: guard.HandoffWritten(handoff),
		Cooldown:       g.cooldown,
		RequestTTL:     g.requestTTL,
		ComplianceTTL:  g.complianceTTL,
	}
	decision := guard.Decide(inputs)

	// Probing costs a tmux subprocess — 5ms of an 8ms evaluation — and every turn of every
	// session runs one of these. It only changes the answer when the answer would
	// otherwise be "ask", so it is not worth paying for on the turns that were never
	// going to ask anything. Re-deciding with the flag set keeps one source of truth for
	// what the outcome is called.
	var target string
	if decision.Fire {
		var inFlight bool
		target, inFlight = g.probePane(res.PID)
		if inFlight {
			inputs.SendInFlight = true
			decision = guard.Decide(inputs)
		}
	}

	event := eventlog.Event{
		Kind:        eventlog.KindGuard,
		Outcome:     decision.Outcome,
		Reason:      decision.Reason,
		Session:     sessionID,
		Target:      target,
		Pct:         int(res.UsedPercentage),
		Threshold:   g.threshold,
		Sidecar:     res.Path,
		SidecarAge:  int64(res.Age.Seconds()),
		Alive:       eventlog.Bool(res.Alive),
		Source:      string(res.Source),
		HandoffPath: handoff,
	}

	if !decision.Fire {
		eventlog.Append(event)
		return
	}

	// A dry run decides and records, and changes nothing — so it can be pointed at a live
	// session to see what the guard would do without arming a cycle that never happens.
	if g.dryRun {
		event.Outcome = guard.OutcomeDryRun
		eventlog.Append(event)
		return
	}

	// State is written before the send, and that ordering is deliberate: a request that
	// went out unrecorded would be asked again on the next turn, which is the loop this
	// whole state machine exists to prevent. The reverse mistake — recording an ask that
	// never went out — is now visible, because the send records its own outcome.
	if err := guard.SaveState(statePath, guard.State{LastFired: time.Now(), Pct: int(res.UsedPercentage)}); err != nil {
		event.Error = err.Error()
	}
	if err := g.request(sessionID, handoff); err != nil {
		event.Error = err.Error()
	}
	eventlog.Append(event)
}

func (g *guardRun) readSessionID() string {
	data, err := io.ReadAll(g.stdin)
	if err != nil {
		return ""
	}
	var payload hookPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ""
	}
	return payload.SessionID
}

// probePane finds the session's pane and asks whether a send already owns it.
//
// Both answers are best-effort. A pane that cannot be resolved is not a reason to refuse
// to think — the decision still has a percentage to judge — so the caller gets an empty
// target and "no send in flight", and the send itself will report the real failure.
func (g *guardRun) probePane(pid int) (target string, inFlight bool) {
	pane, err := tmux.PaneForPID(pid)
	if err != nil {
		return "", false
	}
	busy, err := messenger.SendInFlight(pane)
	if err != nil {
		return pane, false
	}
	return pane, busy
}

// request asks the session to hand off, in the background.
//
// Detached because this runs on the turn-completion path and the send deliberately waits
// for the pane to go idle — which cannot happen while the turn that triggered the hook is
// still finishing.
func (g *guardRun) request(sessionID, handoff string) error {
	return detachedSend(sessionID, g.sendTimeout, handoffMessage(handoff))
}

// handoffMessage is deliberately one line. Newlines injected into the prompt do not
// survive intact — they come back collapsed, gluing the last word of one line to the
// first word of the next — so this is written to read correctly as a single run of text.
func handoffMessage(handoff string) string {
	return "[context guard] This session is at its context handoff threshold, so hand off to yourself " +
		"before continuing. Step 1: write a handoff document to " + handoff + ", addressed to a version of " +
		"you that has lost this conversation entirely — what the task is, what you have established, what " +
		"you were in the middle of, which files and commands matter, and what the next concrete step is; " +
		"prefer specifics (file paths, exact commands, decisions already made and why) over summary. " +
		"Step 2: run the command 'self-compact'. Step 3: after compaction you will be handed " + handoff +
		" and asked to pick up from it. Do this now, before starting any new work."
}

func defaultHandoffDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "handoffs"
	}
	return filepath.Join(home, ".claude", "handoffs")
}

func envInt(name string, fallback int) int {
	if raw := os.Getenv(name); raw != "" {
		var parsed int
		if _, err := fmt.Sscanf(raw, "%d", &parsed); err == nil {
			return parsed
		}
	}
	return fallback
}
