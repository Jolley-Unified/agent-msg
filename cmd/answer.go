package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/answerer"
	"github.com/joshuajolley/agent-msg/internal/target"
	"github.com/spf13/cobra"
)

func newAnswerCmd() *cobra.Command {
	var (
		targetFlag string
		note       string
		dryRun    bool
		self      bool
		pid       int
		sessionID string
		timeout   int
	)

	cmd := &cobra.Command{
		Use:   "answer -t TARGET OPTION",
		Short: "Answer an AskUserQuestion picker on a target pane",
		Long: `Relay a decision into the AskUserQuestion picker a session is waiting on, so the
person deciding does not have to switch panes to answer it.

OPTION is the text of the choice to select, matched against what is on screen. Never an
index: an index means nothing once the list re-renders or the modal advances, and the
matched label is reported back so the caller can confirm what actually landed.

--note attaches text to that option, delivered in the same keystroke sequence as the
selection. If a note was asked for and cannot be delivered, NOTHING is selected and this
exits non-zero. That is not caution for its own sake — a decision is often the note
rather than the choice, and relaying the choice alone would deliver a different decision
than the one made.

This verb answers one thing and refuses everything else:

  AskUserQuestion picker                 answered — the question currently on screen,
                                         whether the call carried one or several
  Permission prompt / approval gate      refused — that gate exists because the action
                                         behind it is hard to undo
  Any dialog it cannot positively        refused
  identify as a question picker

On a call carrying several questions, this answers the one on screen and leaves the rest.
Tab is never pressed: the question that has focus is the question that gets answered, and
the frame is re-read between every keystroke so a picker that moves on aborts instead of
being answered blind.

send is unaffected: it never answers a dialog, including this one. On the tmux path it
refuses outright, and on the peer socket it queues without pressing a key. The separation
is the safety property — typed text at a dialog does not cancel it, it answers it — and
only this verb is allowed to answer one.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolved, err := target.Resolve(target.ResolveRequest{
				Target:      targetFlag,
				Self:        self,
				PID:         pid,
				SessionID:   sessionID,
				RequirePane: true,
			})
			if err != nil {
				return err
			}

			opts := answerer.Options{
				Target:  resolved.Pane,
				Option:  strings.Join(args, " "),
				Note:    note,
				DryRun:  dryRun,
				Verbose: verbose,
				Timeout: time.Duration(timeout) * time.Second,
			}

			result, err := answerer.Answer(opts)
			if err != nil {
				return err
			}
			if dryRun {
				printAnswerDryRun(result, opts)
				return nil
			}
			return printAnswered(result, opts)
		},
	}

	// A refusal here has to be read and acted on, and cobra's default is to print the
	// whole flag table above it — which buries the one line saying which rule fired and
	// what would make it succeed. Usage still prints for an actual usage error.
	cmd.SilenceUsage = true

	cmd.Flags().StringVarP(&targetFlag, "target", "t", "", "target tmux pane (e.g., session:0.0)")
	cmd.Flags().BoolVar(&self, "self", false, "target this pane (the caller's own session)")
	cmd.Flags().IntVar(&pid, "pid", 0, "target the pane running this process id")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "target the pane running this Claude Code session id")
	cmd.Flags().StringVar(&note, "note", "", "text to attach to the option; aborts the whole answer if it cannot be delivered")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be answered without pressing anything")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "max seconds to spend answering")
	cmd.MarkFlagsMutuallyExclusive("target", "self", "pid", "session-id")

	return cmd
}

func printAnswerDryRun(result *answerer.Result, opts answerer.Options) {
	fmt.Println("=== DRY RUN ===")
	fmt.Printf("target:   %s\n", opts.Target)
	fmt.Printf("session:  %s\n", result.SessionStatus)
	fmt.Printf("question: %s\n", result.Prompt)
	fmt.Printf("options:  %s\n", strings.Join(result.Options, " | "))
	fmt.Printf("select:   %s\n", result.MatchedLabel)
	if opts.Note != "" {
		fmt.Printf("note:     %q\n", opts.Note)
	}
	fmt.Println("=== NO ACTION TAKEN ===")
}

// printAnswered reports the matched label rather than what the caller asked for. They can
// differ — a prefix resolves to the full label on screen — and the one that landed is the
// one worth confirming.
func printAnswered(result *answerer.Result, opts answerer.Options) error {
	fmt.Printf("answered %s: %s\n", opts.Target, result.MatchedLabel)
	if result.NoteDelivered {
		fmt.Printf("note delivered: %q\n", opts.Note)
	}
	if result.ClearedNote != "" {
		fmt.Printf("cleared a note already in the field: %q\n", result.ClearedNote)
	}
	return nil
}
