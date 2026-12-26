package cli

import (
	"cmp"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

func (a *app) addCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <RESOURCE>",
		Short: "Add a resource",
		Args:  resourceArgs(0, anyResource),
	}
	a.write(cmd, func(c *Context, args []string) error { return runAdd(c, cmd, resourceNames[args[0]]) })
	f := cmd.Flags()
	f.StringP("name", "n", "", "Resource name (required for manual creation, optional when using --from)")
	var from string
	f.Var(checked{one: &from, check: nonEmpty}, "from", "For skill: Import from file/directory/.skill package path")
	valued(cmd, "from", "<PATH>")
	mcpFlags(cmd, model.DefaultRemoteTransport)
	f.Bool("universal", false, "Deprecated no-op")
	hidden(cmd, "universal")
	acceptFindingsFlag(cmd)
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

func runAdd(c *Context, cmd *cobra.Command, kind resource) error {
	write := func(c *Context, m *manage.Manager) (outcome, error) { return addOne(c, cmd, m, kind) }
	if !c.AgentList {
		return runSingle(c, write)
	}
	// Only MCPs reach here: preflight refuses a sub-agent list.
	ws, err := c.Scope.WriteScope()
	if err != nil {
		return err
	}
	var name string
	if v := flagText(cmd, "name"); v != nil {
		name = *v
	}
	flags := readTransportFlags(cmd)
	// What does not parse fails row by row, under a stand-in here.
	transport := model.McpTransport{Type: model.Stdio, Args: []string{}}
	if t, err := flags.build(flags.command, flags.url, *cmp.Or(flags.transport, &defaultTransport)); err == nil && t != nil {
		transport = *t
	}
	texts := map[string]string{}
	view, err := batch.RunMCPCreate(c.Agents.List, ws, name, transport, func(id model.AgentType) (any, error) {
		payload, err := runRow(c, id, write, texts)
		var coded *model.Error
		switch {
		case err == nil:
			return payload, nil
		case errors.As(err, &coded):
			return nil, coded // without what was being attempted
		}
		return nil, model.InvalidConfig(err.Error())
	})
	if err != nil {
		return err
	}
	// A row credited with another's write has no text of its own.
	return emitAgentView(c, view, func(string) string { return fmt.Sprintf("added mcp '%s'\n", name) })
}

var defaultTransport = model.DefaultRemoteTransport

func addOne(c *Context, cmd *cobra.Command, m *manage.Manager, kind resource) (outcome, error) {
	var none outcome
	f := cmd.Flags()
	log := c.Log()
	if f.Changed("universal") {
		if kind == resSubAgents {
			return none, errors.New("--universal is not valid for sub-agents")
		}
		fmt.Fprintln(c.Stderr, "warning: --universal is deprecated and ignored; skill installs are always "+
			"symlink-only (.aghub master + per-agent link)")
	}
	name, instruction := flagText(cmd, "name"), flagText(cmd, "instruction")
	flags := readTransportFlags(cmd)
	if kind == resMcps {
		if instruction != nil {
			return none, errors.New("--instruction is only valid for sub-agents")
		}
		if name == nil {
			return none, errors.New("--name is required for MCP servers")
		}
		transport, err := flags.build(flags.command, flags.url, *cmp.Or(flags.transport, &defaultTransport))
		if err != nil {
			return none, errors.New(err.Error()) // this path reports CLI_ERROR
		}
		if transport == nil {
			return none, errors.New("Either --command or --url must be specified for MCP servers")
		}
		log.Debugf("Adding MCP server: %s", *name)
		server := model.McpServer{Name: *name, Enabled: true, Transport: *transport}
		if err := m.AddExactMCP(server); err != nil {
			return none, err
		}
		log.Debugf("MCP server added successfully")
		return outcome{server, fmt.Sprintf("added mcp '%s'\n", *name)}, nil
	}
	for _, refused := range []struct {
		flag  string
		given bool
	}{
		{"command", flags.command != nil}, {"url", flags.url != nil},
		{"transport", flags.transport != nil && *flags.transport != model.DefaultRemoteTransport},
		{"header", len(flags.headers) > 0}, {"env", len(flags.env) > 0}, {"timeout", flags.timeout != nil},
		{"from", f.Changed("from")}, {"author", f.Changed("author")}, {"version", f.Changed("version")},
		{"tools", f.Changed("tools")}, {"accept-findings", f.Changed("accept-findings")},
	} {
		if refused.given {
			return none, errors.New("--" + refused.flag + " is not valid for sub-agents")
		}
	}
	description := flagText(cmd, "description")
	switch {
	case name == nil:
		return none, errors.New("--name is required for sub-agents")
	case description == nil:
		return none, errors.New("--description is required for sub-agents")
	case instruction == nil:
		return none, errors.New("--instruction is required for sub-agents")
	}
	log.Debugf("Adding sub-agent: %s", *name)
	a := model.SubAgent{Name: *name, Description: description, Instruction: instruction}
	if err := m.AddSubAgent(a); err != nil {
		return none, err
	}
	log.Debugf("Sub-agent added successfully")
	return outcome{newSubAgentView(a, ""), fmt.Sprintf("added sub-agent '%s'\n", *name)}, nil
}
