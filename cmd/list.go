package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/joshuajolley/agent-msg/internal/target"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	var (
		validOnly bool
		asJSON    bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tmux panes and standalone agent sessions",
		Long: `Scans all tmux panes and live standalone peer-capable Claude sessions (such as
Claude Desktop) and displays their state.

SESSION is what Claude Code reports about itself and is authoritative for whether the
agent is working. PANE is what the terminal shows, which covers non-Claude TUIs (such as
agy) and catches modal dialogs the session registry reports as idle.

Pass --valid to show only reachable agent targets (omitting unknown shells). Pass --json
for machine-readable output.

Use an ADDRESS value (or a standalone session's name) as the -t argument to agent-msg send.

Examples:
  agent-msg list --valid
  agent-msg list --valid --json
  agent-msg send -t work:0.1 "Migration ran on dev."`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			return runList(validOnly, asJSON)
		},
	}

	cmd.Flags().BoolVar(&validOnly, "valid", false, "show only valid reachable agent targets (omit unknown shells)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit targets as JSON")
	return cmd
}

func runList(validOnly, asJSON bool) error {
	disc := target.Discover(target.DiscoverOptions{
		OnCaptureErr: func(address string, err error) {
			if verbose {
				fmt.Fprintf(os.Stderr, "warning: could not capture pane %s: %v\n", address, err)
			}
		},
	})
	if disc.TmuxErr != nil && len(disc.Targets) == 0 {
		return fmt.Errorf("listing panes: %w", disc.TmuxErr)
	}

	targets := disc.Targets
	if validOnly {
		targets = target.ValidOnly(targets)
	}

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(targets)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer func() { _ = w.Flush() }()
	_, _ = fmt.Fprintln(w, "ADDRESS\tTUI\tSESSION\tPANE\tPROMPT")
	for _, t := range targets {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			t.Address,
			t.TUI,
			t.Session,
			t.Pane,
			t.Prompt)
	}
	return nil
}
