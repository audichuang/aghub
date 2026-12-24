package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) enableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enable <RESOURCE> <NAME>",
		Short: "Re-enable a previously disabled MCP server",
		Long:  "MCP servers only. Not every agent supports it; an unsupported one refuses and the error names it.",
		Args:  resourceArgs(1, mcpsOnly),
	}
	cmd.RunE = a.run(func(c *Context, args []string) error { return runToggle(c, args[1], true) })
	argHelp(cmd, "<RESOURCE>", "", "mcps")
	return cmd
}
