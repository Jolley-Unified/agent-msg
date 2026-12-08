package cmd

import (
	"errors"

	"github.com/spf13/cobra"
)

var (
	verbose bool
)

// ErrNotFound reports a lookup that ran correctly and matched nothing. main maps it to
// exit status 3 so a shell caller can tell "nothing to do here" — which for a hook is a
// routine, silent outcome — from "this command is broken", which is worth logging.
var ErrNotFound = errors.New("not found")

func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "agent-msg",
		Short: "Send messages between AI agent TUIs in tmux panes",
		Long: `agent-msg injects messages into AI agent TUI input fields (Claude Code, agy, Codex, etc.)
running in tmux panes. It detects pane state, handles typing conflicts,
and verifies delivery.`,
	}

	// main prints the error and picks the exit status; cobra printing it too made every
	// failure appear twice.
	rootCmd.SilenceErrors = true

	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "enable verbose output")

	sendCmd := newSendCmd()
	rootCmd.AddCommand(sendCmd)
	rootCmd.AddCommand(newAnswerCmd())
	rootCmd.AddCommand(newListCmd())
	rootCmd.AddCommand(newCtxCmd())
	rootCmd.AddCommand(newGuardCmd())
	rootCmd.AddCommand(newEventCmd())

	// Make send the default: if no subcommand is given, run send.
	rootCmd.RunE = sendCmd.RunE
	rootCmd.Flags().AddFlagSet(sendCmd.Flags())
	rootCmd.Args = sendCmd.Args

	return rootCmd
}

// Execute runs the root command.
func Execute() error {
	return newRootCmd().Execute()
}
