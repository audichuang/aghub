package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) pruneLockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prune-lock",
		Short: "Prune skill lock entries whose skill is no longer on disk (skills only)",
		Long:  "Disk-driven and lock-only: never deletes skill files or edits agent config. Defaults to a dry-run; pass --yes to write. Scope follows -g/-p/--all.",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("dry-run", false, "Force a preview even when --yes is also passed. prune-lock already previews without --yes, so this only matters alongside it")
	f.BoolP("yes", "y", false, "Actually write the pruned lock. Without it prune-lock only previews")
	return cmd
}
