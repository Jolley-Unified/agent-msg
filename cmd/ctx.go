package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/joshuajolley/agent-msg/internal/sidecar"
	"github.com/spf13/cobra"
)

func newCtxCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ctx",
		Short: "Inspect the context sidecars the statusline writes",
	}
	cmd.AddCommand(newCtxResolveCmd())
	cmd.AddCommand(newCtxReapCmd())
	return cmd
}

func newCtxReapCmd() *cobra.Command {
	var (
		dir        string
		handoffDir string
		apply      bool
	)

	cmd := &cobra.Command{
		Use:   "reap",
		Short: "Remove sidecars whose processes are gone",
		Long: `Clear out ~/.claude/.ctx: sidecars for processes that have exited, temp files left
behind when the statusline died mid-write, and consumption stamps whose handoff is gone.

Two thirds of that directory is usually garbage, and it never shrinks — which is not
merely untidy: the more stale sidecars accumulate, the likelier a lookup lands on one.

Prints what it would remove and changes nothing unless --apply is given. This deletes
files, unattended, from a directory keyed on process ids that the OS reuses, so it is
deliberately conservative: nothing younger than an hour is touched, a file is only a
candidate if its pid is genuinely not running, and a sidecar is kept if any live session
still claims its session id.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			now := time.Now()
			out := cmd.OutOrStdout()

			plan, err := sidecar.NewStore(dir).Reap(now)
			if err != nil {
				return err
			}
			if handoffDir == "" {
				handoffDir = defaultHandoffDir()
			}
			stamps, err := sidecar.ReapStamps(handoffDir, now)
			if err != nil {
				return err
			}
			plan.Remove = append(plan.Remove, stamps.Remove...)
			plan.Kept += stamps.Kept

			for _, c := range plan.Remove {
				_, _ = fmt.Fprintf(out, "%s\t%s\n", c.Path, c.Reason)
			}
			if !apply {
				_, _ = fmt.Fprintf(out, "\n%d to remove, %d kept (dry run — pass --apply)\n",
					len(plan.Remove), plan.Kept)
				return nil
			}
			removed, err := plan.Apply()
			_, _ = fmt.Fprintf(out, "\n%d removed, %d kept\n", removed, plan.Kept)
			return err
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "", "sidecar directory (default ~/.claude/.ctx)")
	cmd.Flags().StringVar(&handoffDir, "handoff-dir", "", "handoff directory (default ~/.claude/handoffs)")
	cmd.Flags().BoolVar(&apply, "apply", false, "actually remove the files")

	return cmd
}

func newCtxResolveCmd() *cobra.Command {
	var (
		sessionID   string
		pid         int
		dir         string
		registryDir string
		asJSON      bool
	)

	cmd := &cobra.Command{
		Use:   "resolve --session-id ID [--pid PID]",
		Short: "Find the context sidecar belonging to a session",
		Long: `Resolve the ~/.claude/.ctx sidecar for a session and report what it is worth.

The session id is the authority and is required: --pid is only a hint, and a sidecar
that names a different session is rejected rather than returned. Where several sidecars
claim the session — a resumed session leaves its old one behind — the live and most
recently written one wins, never the first one the directory happened to list.

ALIVE means the sidecar's process is still running AND Claude Code's session registry
agrees that pid belongs to this session. A bare "does some process hold this pid" check
would pass for a pid the OS has since handed to something else.

Output is one tab-separated line for shell callers:

    PATH  PID  ALIVE  AGE_SECONDS  USED_PERCENTAGE  SOURCE

SOURCE is "pid" when the hint was right, "scan" when it was absent or missing, and
"scan-after-mismatch" when the hint named another session's sidecar — the stale-pid
hazard actually happening, which is worth counting where it used to be invisible.

Exit status is 3 when the session simply has no sidecar, which is ordinary for a session
that has not rendered a statusline yet.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := sidecar.NewStoreWithRegistry(dir, registryDir).Resolve(sessionID, pid)
			if errors.Is(err, sidecar.ErrNoSidecar) {
				return fmt.Errorf("%w: session %s", ErrNotFound, sessionID)
			}
			if err != nil {
				return err
			}

			if asJSON {
				out := struct {
					sidecar.Sidecar
					Path       string `json:"path"`
					Alive      bool   `json:"alive"`
					AgeSeconds int64  `json:"age_seconds"`
					Source     string `json:"source"`
				}{res.Sidecar, res.Path, res.Alive, int64(res.Age.Seconds()), string(res.Source)}
				enc := json.NewEncoder(os.Stdout)
				return enc.Encode(out)
			}

			// Percentage is truncated rather than rounded because every consumer of it
			// compares against an integer threshold, and rounding 32.6 up to 33 would
			// fire a guard the sidecar does not justify.
			fmt.Printf("%s\t%d\t%t\t%d\t%d\t%s\n",
				res.Path, res.PID, res.Alive,
				int64(res.Age.Seconds()), int64(res.UsedPercentage), res.Source)
			return nil
		},
	}

	cmd.Flags().StringVar(&sessionID, "session-id", "", "session the sidecar must belong to (required)")
	cmd.Flags().IntVar(&pid, "pid", 0, "pid to try first; a hint, not an authority")
	cmd.Flags().StringVar(&dir, "dir", "", "sidecar directory (default ~/.claude/.ctx)")
	cmd.Flags().StringVar(&registryDir, "sessions-dir", "", "session registry directory (default ~/.claude/sessions); travels with --dir")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit one JSON object instead of a TSV line")
	_ = cmd.MarkFlagRequired("session-id")

	return cmd
}
