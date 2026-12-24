package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) disableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "disable <RESOURCE> <NAME>",
		Short: "Disable an MCP server (keeps it in config)",
		Args:  resourceArgs(1, mcpsOnly),
		RunE:  a.run(stub),
	}
	return cmd
}
