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
		transport string
	)

	cmd := &cobra.Command{
		Use:   "send -t TARGET MESSAGE",
		Short: "Send a message to a target tmux pane",
		Long: `Deliver a message to a TUI agent in a tmux pane.

Target: run agent-msg list to find a pane, then pick one:
  -t PANE       a pane such as work:0.1
  --self        this session's own pane
  --pid N       the pane running process N
  --session-id  the pane running that Claude Code session

The message is formatted with a header showing source and target. There are two
delivery paths, chosen by --transport:

peer — the target's Claude Code messaging socket. The message is queued into the
session's own input queue, so nothing waits on the target's state, nothing is typed
at the pane, and text the target has half-typed is left alone. Success means the
frame was queued, not that a reply came. This is the default where it is available.

tmux — input delivered into the pane, for anything the socket cannot carry: agy and
other non-Claude TUIs, sessions speaking another peer protocol, and slash commands,
which only the pane's input layer intercepts. This path waits for the target to finish
what it is doing (--force skips the wait, --timeout bounds it) and refuses a target
showing a dialog — an approval prompt, a question picker, settings/model overlays —
even under --force, because injected text would be consumed as the answer.

That last refusal is a property of pane injection, not a policy: the peer path delivers
to a session sitting on a dialog, because a queued message cannot answer one.

-r adds a line asking the target to reply by running agent-msg back at your pane.
--raw sends without the routing header. Slash commands need --raw and --transport tmux.

Exit codes: 0 sent. 1 error or refusal.

Examples:
  agent-msg send -t work:0.1 "The migration ran on dev."
  agent-msg send -t work:0.1 -r "Which branch should I use?"
  agent-msg send -t work:0.1 --raw --transport tmux "/compact"`,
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
				// Inserted after the subcommand, never appended: an argv that ends
				// with `-- /goal ...` would take an appended flag as message text.
				args := os.Args[1:]
				if !cmd.Flags().Changed("timeout") {
					args = append(args[:1:1], append([]string{"--timeout", strconv.Itoa(detachDefaultTimeout)}, args[1:]...)...)
				}
				return spawnDetached(args)
			}

			if err := validTransport(transport); err != nil {
				return err
			}
			if err := resolveTarget(&target, self, pid, sessionID); err != nil {
				return err
			}

			opts := messenger.SendOptions{
				Target:    target,
				Message:   msg,
				Respond:   respond,
				DryRun:    dryRun,
				Force:     force,
				Raw:       raw,
				Timeout:   time.Duration(timeout) * time.Second,
				Verbose:   verbose,
				Transport: messenger.Transport(transport),
			}

			result, err := messenger.Send(opts)
			if err != nil {
				return err
			}

			if dryRun {
				printDryRun(result, opts)
				return nil
			}

			// "queued" and "delivered" are different claims, and callers act on the
			// difference: the keystroke path verifies the message left the input buffer,
			// where the peer path knows only that the listener took the frame.
			if result.Transport == messenger.TransportPeer {
				fmt.Printf("queued to %s (peer socket)\n", opts.Target)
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
	cmd.Flags().BoolVar(&force, "force", false, "tmux path: inject without waiting for a busy target")
	cmd.Flags().BoolVar(&raw, "raw", false, "send without the routing header (required for slash commands)")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "tmux path: max wait time in seconds")
	cmd.Flags().StringVar(&transport, "transport", string(messenger.TransportAuto), "delivery path: auto, peer, or tmux")
	// Cobra keys this off whether the flag was *given*, which sniffing the values cannot
	// do: `--pid 0` and `--target ""` are explicit choices, not absent ones.
	cmd.MarkFlagsMutuallyExclusive("target", "self", "pid", "session-id")

	return cmd
}

// validTransport rejects an unrecognised --transport rather than silently treating it as
// auto, which would hide a typo behind a send that worked.
func validTransport(name string) error {
	switch messenger.Transport(name) {
	case messenger.TransportAuto, messenger.TransportPeer, messenger.TransportTmux:
		return nil
	}
	return fmt.Errorf("unknown transport %q: want auto, peer, or tmux", name)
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
	fmt.Printf("via:     %s\n", result.Transport)
	// The peer path never detects the TUI or reads the pane, so both are blank there —
	// blank fields with no transport line read as a failed detection.
	if result.Transport == messenger.TransportTmux {
		fmt.Printf("TUI:     %s\n", result.ProfileName)
		fmt.Printf("state:   %s\n", result.TargetState)
	}
	if result.SessionStatus != "" {
		fmt.Printf("session: %s\n", result.SessionStatus)
	}
	if result.SavedPrompt != "" {
		fmt.Printf("save:    %q\n", result.SavedPrompt)
	}
	fmt.Printf("message: %s\n", result.MessageSent)
	fmt.Println("=== NO ACTION TAKEN ===")
}
