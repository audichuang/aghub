package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) describeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "describe <RESOURCE> <NAME>",
		Short: "Show detailed info about a resource",
		Args:  resourceArgs(1, anyResource),
		RunE:  a.run(stub),
	}
	return cmd
}
