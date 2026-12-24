package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) pruneLockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prune-lock",
		Short: "Prune skill lock entries whose skill is no longer on disk (skills only)",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("dry-run", false, "Force a preview even with --yes")
	f.BoolP("yes", "y", false, "Actually write the pruned lock")
	return cmd
}
