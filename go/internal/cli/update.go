package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) updateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update <RESOURCE> <NAME>",
		Short: "Update an existing resource",
		Args:  resourceArgs(1, anyResource),
		RunE:  a.run(stub),
	}
	mcpFlags(cmd, "")
	return cmd
}
