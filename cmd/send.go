package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/messenger"
	"github.com/joshuajolley/agent-msg/internal/tmux"
	"github.com/spf13/cobra"
)

func newSendCmd() *cobra.Command {
	var (
		target  string
		respond bool
		dryRun  bool
		force   bool
		self    bool
		raw     bool
		timeout int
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

			if self {
				if target != "" {
					return fmt.Errorf("--self and --target are mutually exclusive")
				}
				own, err := tmux.CurrentPane()
				if err != nil {
					return fmt.Errorf("--self: %w", err)
				}
				target = own
			}
			if target == "" {
				return fmt.Errorf("a target is required: pass --target or --self")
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
	cmd.Flags().BoolVarP(&respond, "respond", "r", false, "append response instructions")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show plan without injecting")
	cmd.Flags().BoolVar(&force, "force", false, "inject without waiting for a busy target")
	cmd.Flags().BoolVar(&raw, "raw", false, "send without the routing header (required for slash commands)")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "max wait time in seconds")

	return cmd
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
