package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) repairCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "repair [NAME]",
		Short: "Repair a skill's on-disk layout: migrate, relink, or reconcile it",
		Args:  cobra.MaximumNArgs(1),
		RunE:  a.run(stub),
	}
	cmd.Aliases = []string{"migrate"}
	cmd.Flags().BoolP("yes", "y", false, "Actually write")
	return cmd
}
