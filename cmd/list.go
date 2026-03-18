package cmd

import (
	"fmt"
	"os"

	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/tmux"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List tmux panes with detected TUI agents",
		Long:  `Scans all tmux panes, detects running AI agent TUIs, and displays their state.`,
		RunE:  runList,
	}
}

func runList(cmd *cobra.Command, args []string) error {
	panes, err := tmux.ListPanes()
	if err != nil {
		return fmt.Errorf("listing panes: %w", err)
	}

	registry := profile.NewRegistry()

	fmt.Fprintf(os.Stdout, "%-25s %-15s %-12s %s\n", "ADDRESS", "TUI", "STATE", "PROMPT")
	fmt.Fprintf(os.Stdout, "%-25s %-15s %-12s %s\n", "-------", "---", "-----", "------")

	for _, pane := range panes {
		content, err := tmux.CapturePaneContent(pane.Address)
		if err != nil {
			if verbose {
				fmt.Fprintf(os.Stderr, "warning: could not capture pane %s: %v\n", pane.Address, err)
			}
			continue
		}

		detected := registry.Detect(content)
		if detected == nil {
			if verbose {
				fmt.Fprintf(os.Stdout, "%-25s %-15s %-12s %s\n", pane.Address, "-", "-", "-")
			}
			continue
		}

		state := detected.DetectState(content)
		prompt := detected.ParsePromptContent(content)
		prompt = truncate(prompt, 40)

		fmt.Fprintf(os.Stdout, "%-25s %-15s %-12s %s\n", pane.Address, detected.Name(), state, prompt)
	}

	return nil
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}
