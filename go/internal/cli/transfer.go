package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) transferCmd() *cobra.Command {
	leaf := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: a.run(stub)}
		sourceFlags(cmd, "copy")
		var to []string
		cmd.Flags().Var(checked{list: &to, check: isAgent}, "to", "Target agent (repeatable) to copy the resource into. At least one is required — a transfer to no destinations is meaningless (the core guard rejects it too; this just fails fast at parse with a usage error)")
		valued(cmd, "to", "<TO>...")
		greedy(cmd, "to")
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
func sourceFlags(cmd *cobra.Command, verb string) {
	var from string
	cmd.Flags().Var(checked{one: &from, check: isAgent}, "from-agent", "Source agent the resource is read from")
	cmd.Flags().String("name", "", "Name of the resource to "+verb)
	require(cmd, "from-agent", "name")
}
