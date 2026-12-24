package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) deleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <RESOURCE> <NAME>",
		Short: "Delete a resource permanently",
		Args:  resourceArgs(1, anyResource),
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("all-agents", false, "For skills: remove it from EVERY agent, not just --agent")
	f.Bool("dry-run", false, "Force a preview even with --yes")
	f.BoolP("yes", "y", false, "Actually perform the removal")
	return cmd
}
