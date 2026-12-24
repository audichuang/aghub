package cli

import (
	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
)

func (a *app) addCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <RESOURCE>",
		Short: "Add a resource",
		Args:  resourceArgs(0, anyResource),
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.StringP("name", "n", "", "Resource name (required unless --from is used)")
	var from string
	f.Var(checked{one: &from, check: nonEmpty}, "from", "For skill: import from a file, directory or .skill package `PATH`")
	mcpFlags(cmd, model.DefaultRemoteTransport)
	f.Bool("universal", false, "Deprecated no-op")
	hidden(cmd, "universal")
	return cmd
}

// mcpFlags declares the flags add and update share.
func mcpFlags(cmd *cobra.Command, transport string) {
	f := cmd.Flags()
	f.StringP("command", "c", "", "For MCP: command to run")
	f.StringP("url", "u", "", "For MCP: URL for HTTP/SSE transport")
	f.StringP("transport", "t", transport, "For MCP with URL: transport `TYPE` (streamable-http, sse)")
	f.StringArray("header", nil, "For MCP with URL: HTTP header `KEY:VALUE`")
	f.StringArrayP("env", "e", nil, "For MCP with command: environment variable `KEY=VALUE`")
	f.Uint64("timeout", 0, "For MCP: request timeout in `SECONDS`")
	f.StringP("description", "d", "", "For skill / sub-agent: description")
	f.String("instruction", "", "For sub-agent: instruction text (the markdown body)")
	f.String("author", "", "For skill: author name")
	f.String("version", "", "For skill: version written into the frontmatter")
	// Comma-separated: split each value on "," when using it.
	f.StringArray("tools", nil, "For skill: comma-separated tool names")
	cmd.MarkFlagsMutuallyExclusive("command", "url")
}
