package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/joshuajolley/agent-msg/internal/messenger"
	"github.com/spf13/cobra"
)

func newSendCmd() *cobra.Command {
	var (
		target  string
		respond bool
		dryRun  bool
		timeout int
	)

	cmd := &cobra.Command{
		Use:   "send -t TARGET MESSAGE",
		Short: "Send a message to a target tmux pane",
		Long: `Inject a message into a TUI agent's input field in a tmux pane.
The message is formatted with a header showing source and target.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			msg := strings.Join(args, " ")

			opts := messenger.SendOptions{
				Target:  target,
				Message: msg,
				Respond: respond,
				DryRun:  dryRun,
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
	cmd.Flags().BoolVarP(&respond, "respond", "r", false, "append response instructions")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show plan without injecting")
	cmd.Flags().IntVar(&timeout, "timeout", 30, "max wait time in seconds")
	_ = cmd.MarkFlagRequired("target")

	return cmd
}

func printDryRun(result *messenger.SendResult, opts messenger.SendOptions) {
	fmt.Println("=== DRY RUN ===")
	fmt.Printf("target:  %s\n", opts.Target)
	fmt.Printf("TUI:     %s\n", result.ProfileName)
	fmt.Printf("state:   %s\n", result.TargetState)
	if result.SavedPrompt != "" {
		fmt.Printf("save:    %q\n", result.SavedPrompt)
	}
	fmt.Printf("message: %s\n", result.MessageSent)
	fmt.Println("=== NO ACTION TAKEN ===")
}
