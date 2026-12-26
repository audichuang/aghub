package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) applyUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply-update <RESOURCE> [NAME]",
		Short: "Apply an available skill update from the lock's source/ref/skillPath",
	}
	cmd.RunE = a.run(func(c *Context, args []string) error { return applyUpdate(c, cmd, args) })
	f := cmd.Flags()
	f.Bool("outdated", false, "Update EVERY skill in the selected scope that `check --online` reports as update-available, across all sources. Without --yes it only lists them. Renamed skills are skipped (use `source accept-rename`). One scope per run: `-g` (default) or `-p`")
	f.BoolP("yes", "y", false, "Actually overwrite installed skill files. Without it apply-update refuses outright for a single name, and only previews with --outdated")
	overwriteEditsFlag(cmd)
	acceptFindingsFlag(cmd)
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		names := 1
		if outdated, _ := cmd.Flags().GetBool("outdated"); outdated {
			names = 0
		}
		return resourceArgs(names, skillsOnly)(cmd, args)
	}
	argHelp(cmd, "<RESOURCE>", "Skills only", "skills")
	argHelp(cmd, "[NAME]", "The skill to update. Omit it and pass --outdated to update every skill `check --online` reports as update-available")
	cmd.Annotations["[NAME]"+conflicts] = "outdated"
	return cmd
}
