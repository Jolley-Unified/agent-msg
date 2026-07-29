package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/messenger"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
	"github.com/spf13/cobra"
)

func newSendCmd() *cobra.Command {
	var (
		target    string
		respond   bool
		dryRun    bool
		force     bool
		self      bool
		raw       bool
		detach    bool
		pid       int
		sessionID string
		timeout   int
	)

	cmd := &cobra.Command{
		Use:   "send -t TARGET MESSAGE",
		Short: "Send a message to a target tmux pane",
		Long: `Inject a message into a TUI agent's input field in a tmux pane.

The message is formatted with a header showing source and target. By default the
send waits for the target to finish what it is doing; --force skips the wait.

A target showing a dialog — an approval prompt, a question picker, the rewind menu —
is always refused, including under --force, because injected text would be consumed
as the answer.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			msg := strings.Join(args, " ")

			// Detaching happens before anything else is resolved: the work belongs to
			// the background copy, and doing it twice would mean two senders racing for
			// the same pane.
			if detach && !alreadyDetached() {
				// The default has to be pushed into the child's argv, not into this
				// process's variable. The child re-parses the command line from scratch,
				// so anything decided here and not passed along is simply forgotten —
				// and it would silently fall back to the interactive 30s default, which
				// for the resume hook means giving up on a pane that is merely still
				// finishing its post-compaction turn.
				args := os.Args[1:]
				if !cmd.Flags().Changed("timeout") {
					args = append(args, "--timeout", strconv.Itoa(detachDefaultTimeout))
				}
				return spawnDetached(args)
			}

			if err := resolveTarget(&target, self, pid, sessionID); err != nil {
				return err
			}

			opts := messenger.SendOptions{
				Target:  target,
				Message: msg,
				Respond: respond,
				DryRun:  dryRun,
				Force:   force,
				Raw:     raw,
				Timeout: time.Duration(timeout) * time.Second,
				Verbose: verbose,
			}

			result, err := messenger.Send(opts)
			if err != nil {
				return err
			}

			if dryRun {
				printDryRun(result, opts)
				return nil
			}

			fmt.Printf("delivered to %s (%s)\n", opts.Target, result.ProfileName)
			if result.RestoredPrompt {
				fmt.Println("restored saved prompt content")
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&target, "target", "t", "", "target tmux pane (e.g., session:0.0)")
	cmd.Flags().BoolVar(&self, "self", false, "target this pane (the caller's own session)")
	cmd.Flags().IntVar(&pid, "pid", 0, "target the pane running this process id")
	cmd.Flags().StringVar(&sessionID, "session-id", "", "target the pane running this Claude Code session id")
	cmd.Flags().BoolVar(&detach, "detach", false, "return immediately and finish the send in the background")
	cmd.Flags().BoolVarP(&respond, "respond", "r", false, "append response instructions")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show plan without injecting")
	cmd.Flags().BoolVar(&force, "force", false, "inject without waiting for a busy target")
	cmd.Flags().BoolVar(&raw, "raw", false, "send without the routing header (required for slash commands)")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "max wait time in seconds")
	// Cobra keys this off whether the flag was *given*, which sniffing the values cannot
	// do: `--pid 0` and `--target ""` are explicit choices, not absent ones.
	cmd.MarkFlagsMutuallyExclusive("target", "self", "pid", "session-id")

	return cmd
}

// resolveTarget settles which pane to write to from the three ways of naming one.
//
// --self exists for callers that are the target: an agent messaging itself, or a hook
// running as a child of the session it belongs to. --pid covers callers that hold a
// Claude Code pid — from the session registry — but don't know where it is displayed.
// --session-id covers the hooks, which are handed a session id and should not have to
// reason about pids at all: the pid↔session join already exists here, so doing it in
// shell was duplicating a lookup the binary can do properly.
// Mutual exclusion is enforced by cobra at flag-parse time; this only has to turn
// whichever one was given into a pane address.
func resolveTarget(target *string, self bool, pid int, sessionID string) error {
	switch {
	case sessionID != "":
		sess, err := session.NewStore("").BySessionID(sessionID)
		if err != nil {
			return fmt.Errorf("--session-id %s: %w", sessionID, err)
		}
		pane, err := tmux.PaneForPID(sess.PID)
		if err != nil {
			return fmt.Errorf("--session-id %s: %w", sessionID, err)
		}
		*target = pane
	case self:
		own, err := tmux.CurrentPane()
		if err != nil {
			return fmt.Errorf("--self: %w", err)
		}
		*target = own
	case pid != 0:
		pane, err := tmux.PaneForPID(pid)
		if err != nil {
			return fmt.Errorf("--pid: %w", err)
		}
		*target = pane
	case *target == "":
		return fmt.Errorf("a target is required: pass --target, --self, or --pid")
	}
	return nil
}

func printDryRun(result *messenger.SendResult, opts messenger.SendOptions) {
	fmt.Println("=== DRY RUN ===")
	fmt.Printf("target:  %s\n", opts.Target)
	fmt.Printf("TUI:     %s\n", result.ProfileName)
	fmt.Printf("state:   %s\n", result.TargetState)
	if result.SessionStatus != "" {
		fmt.Printf("session: %s\n", result.SessionStatus)
	}
	if result.SavedPrompt != "" {
		fmt.Printf("save:    %q\n", result.SavedPrompt)
	}
	fmt.Printf("message: %s\n", result.MessageSent)
	fmt.Println("=== NO ACTION TAKEN ===")
}
