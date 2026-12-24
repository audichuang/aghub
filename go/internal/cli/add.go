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
	f.StringP("name", "n", "", "Resource name (required for manual creation, optional when using --from)")
	var from string
	f.Var(checked{one: &from, check: nonEmpty}, "from", "For skill: Import from file/directory/.skill package path")
	valued(cmd, "from", "<PATH>")
	mcpFlags(cmd, model.DefaultRemoteTransport)
	f.Bool("universal", false, "Deprecated no-op")
	hidden(cmd, "universal")
	// Where add words it differently from update.
	for name, usage := range map[string]string{
		"command":   `For MCP: command to run (e.g., "npx -y @modelcontextprotocol/server-filesystem /path")`,
		"url":       `For MCP: URL for HTTP/SSE transport (e.g., "http://localhost:3000")`,
		"transport": "For MCP with URL: Transport type (streamable-http, sse)",
		"header":    `For MCP with URL: HTTP headers (e.g., "Authorization:Bearer token")`,
		"env":       `For MCP with command: Environment variables (e.g., "KEY=value")`,
		"tools":     "For skill: Comma-separated list of tool names",
	} {
		f.Lookup(name).Usage = usage
	}
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}

// mcpFlags declares the flags add and update share.
func mcpFlags(cmd *cobra.Command, transport string) {
	f := cmd.Flags()
	f.StringP("command", "c", "", "For MCP: command to run")
	f.StringP("url", "u", "", "For MCP: URL for HTTP/SSE transport")
	f.StringP("transport", "t", transport, "For MCP: switch the transport kind (streamable-http, sse); absent keeps the current kind. On a stdio server it needs --url")
	f.StringArray("header", nil, "For MCP with URL: HTTP headers")
	f.StringArrayP("env", "e", nil, "For MCP with command: Environment variables")
	f.Var(new(seconds), "timeout", "For MCP: request timeout in seconds")
	f.StringP("description", "d", "", "For skill / sub-agent: Description")
	f.String("instruction", "", "For sub-agent: instruction text (the markdown body)")
	f.String("author", "", "For skill: Author name")
	f.String("version", "", "For skill: Version string written into the skill's frontmatter (no `-v` short — that is the global --verbose)")
	// Comma-separated: split each value on "," when using it.
	f.StringArray("tools", nil, "For skill: Comma-separated tool names; pass --tools '' to clear")
	valued(cmd, "transport", "<TYPE>")
	valued(cmd, "header", "<KEY:VALUE>")
	valued(cmd, "env", "<KEY=VALUE>")
	valued(cmd, "timeout", "<SECONDS>")
	annotate(cmd, "command", conflicts, "url")
}
