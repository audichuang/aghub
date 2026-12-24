package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) transferCmd() *cobra.Command {
	leaf := func(use, short string) *cobra.Command {
		// --to takes several values: the extra positionals belong to it.
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ArbitraryArgs, RunE: a.run(stub)}
		sourceFlags(cmd)
		var to []string
		cmd.Flags().Var(checked{list: &to, check: isAgent}, "to", "Target agent (repeatable)")
		require(cmd, "to")
		return cmd
	}
	return a.group(&cobra.Command{Use: "transfer", Short: "Copy a resource from one agent into one or more target agents"},
		leaf("skill", "Copy a skill from one agent into one or more target agents"),
		leaf("mcp", "Copy an MCP server from one agent into one or more target agents"),
		leaf("sub-agent", "Copy a sub-agent from one agent into one or more target agents"),
	)
}

// sourceFlags declares what transfer and reconcile share.
func sourceFlags(cmd *cobra.Command) {
	var from string
	cmd.Flags().Var(checked{one: &from, check: isAgent}, "from-agent", "Source agent the resource is read from")
	cmd.Flags().String("name", "", "Name of the resource")
	require(cmd, "from-agent", "name")
}
