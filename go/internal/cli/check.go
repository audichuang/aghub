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
	// Rust declares the value optional, but its empty default is not a valid
	// path: the flag without a value is a usage error in the oracle.
	var result string
	f.Var(checked{one: &result, check: nonEmpty}, "write-result", "Write a sidecar JSON summary to `PATH`")
	return cmd
}
