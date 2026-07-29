package cmd

import (
	"github.com/joshuajolley/agent-msg/internal/eventlog"
	"github.com/spf13/cobra"
)

// newEventCmd lets a shell caller append to the same log everything else writes to.
//
// Without it the loop is legible in two halves: the guard and every send in structured
// JSONL, and the resume hook's decisions in prose in a different file. That split is not
// academic — `self-compact` tells the agent to watch events.jsonl to see its compaction
// land, and the hook that finishes the cycle was the one thing that never appeared there.
func newEventCmd() *cobra.Command {
	var (
		kind    string
		outcome string
		reason  string
		session string
		target  string
		handoff string
		errText string
	)

	cmd := &cobra.Command{
		Use:   "event --outcome OUTCOME",
		Short: "Append one line to the event log",
		Long: `Append a single event, for callers that are not the Go code — the hooks, mainly.

Exists so the shell half of the loop lands in the same file as the rest of it. A decision
recorded somewhere else is a decision nobody will find.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			eventlog.Append(eventlog.Event{
				Kind:        eventlog.Kind(kind),
				Outcome:     outcome,
				Reason:      reason,
				Session:     session,
				Target:      target,
				HandoffPath: handoff,
				Error:       errText,
			})
			return nil
		},
	}

	cmd.Flags().StringVar(&kind, "kind", string(eventlog.KindGuard), "event kind")
	cmd.Flags().StringVar(&outcome, "outcome", "", "what happened (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "why")
	cmd.Flags().StringVar(&session, "session", "", "session id this concerns")
	cmd.Flags().StringVar(&target, "target", "", "pane address, when there is one")
	cmd.Flags().StringVar(&handoff, "handoff", "", "handoff document this concerns")
	cmd.Flags().StringVar(&errText, "error", "", "error text, when something failed")
	_ = cmd.MarkFlagRequired("outcome")

	return cmd
}
