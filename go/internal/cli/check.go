package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) checkCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check <RESOURCE>",
		Short: "Check installed skills for available updates",
		Args:  resourceArgs(0, skillsOnly),
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("online", false, "Check upstream over the network")
	aliasFlag(cmd, "check-remote", "online")
	// The value is optional; noResultPath means the default location.
	f.String("write-result", "", "Write a sidecar JSON summary to `PATH`")
	f.Lookup("write-result").NoOptDefVal = noResultPath
	return cmd
}

// noResultPath is --write-result given without a path.
const noResultPath = "\x00"
