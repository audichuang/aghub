package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) reconcileCmd() *cobra.Command {
	leaf := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: a.run(stub)}
		sourceFlags(cmd, "reconcile")
		var add, remove []string
		f := cmd.Flags()
		f.Var(checked{list: &add, split: true, check: isAgent}, "add", "Agent to copy the resource into: repeatable, or a comma-separated list (like `-a`)")
		f.Var(checked{list: &remove, split: true, check: isAgent}, "remove", "Agent to remove the resource from: repeatable, or a comma-separated list (like `-a`)")
		f.Bool("dry-run", false, "Only list what would change (this is the default when --remove is given)")
		f.BoolP("yes", "y", false, "Actually perform removals (without it, a reconcile that removes is a dry-run)")
		return cmd
	}
	return a.group(&cobra.Command{Use: "reconcile", Short: "Add/remove a resource across agents to match a desired set"},
		leaf("skill", "Add/remove a skill across agents to match the given set"),
		leaf("mcp", "Add/remove an MCP server across agents to match the given set"),
		leaf("sub-agent", "Add/remove a sub-agent across agents to match the given set"),
	)
}
