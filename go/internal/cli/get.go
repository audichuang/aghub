package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) getCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <RESOURCE>",
		Short: "List resources (skills, mcps, sub-agents)",
		Args:  resourceArgs(0, anyResource),
		RunE:  a.run(stub),
	}
	return cmd
}
