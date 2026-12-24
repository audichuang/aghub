package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) disableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "disable <RESOURCE> <NAME>",
		Short: "Disable an MCP server (keeps it in config)",
		Long:  "MCP servers only. Not every agent supports it; an unsupported one refuses and the error names it.",
		Args:  resourceArgs(1, mcpsOnly),
	}
	cmd.RunE = a.run(func(c *Context, args []string) error { return runToggle(c, args[1], false) })
	argHelp(cmd, "<RESOURCE>", "", "mcps")
	return cmd
}
