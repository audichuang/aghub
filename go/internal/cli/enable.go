package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) enableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enable <RESOURCE> <NAME>",
		Short: "Re-enable a previously disabled MCP server",
		Args:  resourceArgs(1, mcpsOnly),
		RunE:  a.run(stub),
	}
	return cmd
}
