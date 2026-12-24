package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) doctorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose installed skills: source, on-disk master, and lock health (read-only)",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("verify-links", false, "Verify each selected agent's skill referrer against the Master")
	f.Bool("fail-on-issues", false, "Exit non-zero when any issue is found")
	return cmd
}
