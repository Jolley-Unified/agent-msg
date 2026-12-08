package cmd

import (
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/joshuajolley/agent-msg/internal/format"
	"github.com/joshuajolley/agent-msg/internal/profile"
	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List tmux panes with detected TUI agents",
		Long: `Scans all tmux panes, detects running AI agent TUIs, and displays their state.

SESSION is what Claude Code reports about itself and is authoritative for whether the
agent is working. PANE is what the terminal shows, which covers non-Claude TUIs (such as
agy) and catches modal dialogs the session registry reports as idle.

Use an ADDRESS value as the -t argument to agent-msg send (see agent-msg send --help).

Example:
  agent-msg send -t work:0.1 "Migration ran on dev."`,
		RunE: runList,
	}
}

func runList(cmd *cobra.Command, args []string) error {
	panes, err := tmux.ListPanes()
	if err != nil {
		return fmt.Errorf("listing panes: %w", err)
	}

	registry := profile.NewRegistry()

	// Resolved in one pass rather than per pane: a per-pane lookup re-reads the whole
	// process table for every pane that isn't directly a session owner, which on a busy
	// machine is most of them.
	pids := make([]int, 0, len(panes))
	for _, pane := range panes {
		if pid, err := strconv.Atoi(pane.PID); err == nil {
			pids = append(pids, pid)
		}
	}
	sessions := session.NewStore("").Index(pids)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer func() { _ = w.Flush() }()
	_, _ = fmt.Fprintln(w, "ADDRESS\tTUI\tSESSION\tPANE\tPROMPT")

	for _, pane := range panes {
		content, err := tmux.CapturePaneContent(pane.Address)
		if err != nil {
			if verbose {
				fmt.Fprintf(os.Stderr, "warning: could not capture pane %s: %v\n", pane.Address, err)
			}
			continue
		}

		detected, obs := registry.Detect(content)
		if detected == nil {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", pane.Address, "unknown", "-", "-", "-")
			continue
		}

		sessionState := "-"
		if pid, err := strconv.Atoi(pane.PID); err == nil {
			if sess, ok := sessions[pid]; ok {
				sessionState = sess.Describe()
			}
		}

		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			pane.Address,
			detected.Name(),
			sessionState,
			obs.State,
			format.Truncate(obs.Prompt, 40))
	}

	return nil
}
