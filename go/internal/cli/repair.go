package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) repairCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "repair [NAME]",
		Short: "Repair a skill's on-disk layout: migrate, relink, or reconcile it",
		Long:  "One verb for every non-conformant shape — from inside an agent session you know the skill is misbehaving, not which shape you hit. Omit <NAME> to repair every skill the lock names at this scope. Defaults to a dry-run; pass --yes to apply. Exits 1 when something was refused.",
		Args:  cobra.MaximumNArgs(1),
		RunE:  a.run(stub),
	}
	cmd.Aliases = []string{"migrate"}
	cmd.Flags().BoolP("yes", "y", false, "Actually write. Without it repair only previews")
	argHelp(cmd, "[NAME]", "Skill to repair. Omitted = every skill the lock names at this scope")
	return cmd
}
