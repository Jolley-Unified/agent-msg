package cmd

import (
	"github.com/spf13/cobra"
)

var (
	verbose bool
)

func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "agent-msg",
		Short: "Send messages between AI agent TUIs in tmux panes",
		Long: `agent-msg injects messages into AI agent TUI input fields (Claude Code, Codex, etc.)
running in tmux panes. It detects pane state, handles typing conflicts,
and verifies delivery.`,
	}

	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "enable verbose output")

	rootCmd.AddCommand(newListCmd())
	rootCmd.AddCommand(newSendCmd())

	return rootCmd
}

// Execute runs the root command.
func Execute() error {
	return newRootCmd().Execute()
}
