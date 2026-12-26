package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
)

func (a *app) updateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update <RESOURCE> <NAME>",
		Short: "Update an existing resource",
		Args:  resourceArgs(1, anyResource),
	}
	a.write(cmd, func(c *Context, args []string) error { return runUpdate(c, cmd, resourceNames[args[0]], args[1]) })
	mcpFlags(cmd, "")
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}

func runUpdate(c *Context, cmd *cobra.Command, kind resource, name string) error {
	write := func(c *Context, m *manage.Manager) (outcome, error) { return updateOne(c, cmd, m, kind, name) }
	if !c.AgentList {
		return runSingle(c, write)
	}
	// The transport the rows will write, as far as the flags alone tell.
	flags := readTransportFlags(cmd)
	var transport *model.McpTransport
	switch {
	case flags.command != nil:
		transport, _ = flags.build(flags.command, flags.url, model.DefaultRemoteTransport)
	case flags.transport != nil:
		// Only the kind is checked, so any URL stands in.
		url := "http://placeholder.invalid"
		if flags.url != nil {
			url = *flags.url
		}
		transport, _ = flags.build(nil, &url, *flags.transport)
	}
	return runListed(c, false, transport, write)
}

func updateOne(c *Context, cmd *cobra.Command, m *manage.Manager, kind resource, name string) (outcome, error) {
	var none outcome
	log := c.Log()
	flags := readTransportFlags(cmd)
	instruction := flagText(cmd, "instruction")
	if kind == resMcps {
		if instruction != nil {
			return none, errors.New("--instruction is only valid for sub-agents")
		}
		log.Debugf("Updating MCP server: %s", name)
		headers, env, err := flags.parsed()
		if err != nil {
			return none, err
		}
		updated, err := m.UpdateMCP(name, func(s *model.McpServer) (err error) {
			s.Transport, err = flags.edit(s.Transport, headers, env)
			return err
		})
		if err != nil {
			return none, err
		}
		log.Debugf("MCP server updated successfully")
		return outcome{updated, fmt.Sprintf("updated mcp '%s'\n", updated.Name)}, nil
	}
	f := cmd.Flags()
	for _, refused := range []struct {
		flag  string
		given bool
	}{
		{"command", flags.command != nil}, {"url", flags.url != nil}, {"transport", flags.transport != nil},
		{"header", len(flags.headers) > 0}, {"env", len(flags.env) > 0}, {"timeout", flags.timeout != nil},
		{"author", f.Changed("author")}, {"version", f.Changed("version")}, {"tools", f.Changed("tools")},
	} {
		if refused.given {
			return none, errors.New("--" + refused.flag + " is not valid for sub-agents")
		}
	}
	description := flagText(cmd, "description")
	if description == nil && instruction == nil {
		return none, errors.New("nothing to update: pass -d and/or --instruction")
	}
	log.Debugf("Updating sub-agent: %s", name)
	if err := m.UpdateSubAgent(name, description, instruction); err != nil {
		return none, err
	}
	log.Debugf("Sub-agent updated successfully")
	updated := m.SubAgent(name)
	if updated == nil {
		return none, model.ResourceNotFound("sub-agent", name)
	}
	return outcome{newSubAgentView(*updated, ""), fmt.Sprintf("updated sub-agent '%s'\n", name)}, nil
}
