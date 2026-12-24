package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) applyUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply-update <RESOURCE> <NAME>",
		Short: "Apply an available skill update from the lock's source/ref/skillPath",
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("outdated", false, "Update EVERY skill that `check --online` reports as update-available")
	f.BoolP("yes", "y", false, "Actually overwrite installed skill files")
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		names := 1
		if outdated, _ := cmd.Flags().GetBool("outdated"); outdated {
			names = 0
		}
		return resourceArgs(names, skillsOnly)(cmd, args)
	}
	return cmd
}
