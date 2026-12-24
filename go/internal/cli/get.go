package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

func (a *app) getCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <RESOURCE>",
		Short: "List resources (skills, mcps, sub-agents)",
		Args:  resourceArgs(0, anyResource),
		RunE:  a.run(get),
	}
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}

// mcpRow and subAgentView carry the owning agent in cross-agent listings only.
type mcpRow struct {
	Name      string              `json:"name"`
	Enabled   bool                `json:"enabled"`
	Transport model.McpTransport  `json:"transport"`
	Timeout   *uint64             `json:"timeout,omitempty"`
	Source    *model.ConfigSource `json:"source,omitempty"`
	Agent     model.AgentType     `json:"agent,omitempty"`
	Type      string              `json:"type"`
}

type subAgentView struct {
	Name        string              `json:"name"`
	Description *string             `json:"description"`
	Instruction *string             `json:"instruction"`
	SourcePath  *string             `json:"source_path,omitempty"`
	Source      *model.ConfigSource `json:"source,omitempty"`
	Agent       model.AgentType     `json:"agent,omitempty"`
}

func newSubAgentView(s model.SubAgent, agent model.AgentType) subAgentView {
	return subAgentView{s.Name, s.Description, s.Instruction, s.SourcePath, s.Source, agent}
}

func get(c *Context, args []string) error {
	kind := resourceNames[args[0]]
	if kind == resSkills {
		return stub(c, args)
	}
	log := c.Log()
	var loaded []load.AgentResources
	across := c.Agents.All || c.AgentList
	switch {
	case c.Agents.All:
		log.Debugf("Loading resources for all agents (scope: %s)", load.ScopeName(c.Scope.Kind()))
		loaded = load.All(c.Scope.Kind(), c.Scope.ProjectRoot(), log)
	case c.AgentList:
		loaded = load.All(c.Scope.Kind(), c.Scope.ProjectRoot(), log)
		loaded = slices.DeleteFunc(loaded, func(r load.AgentResources) bool {
			return !slices.Contains(c.Agents.List, r.Agent)
		})
	default:
		d, r, err := loadAgent(c)
		if err != nil {
			return err
		}
		if kind == resSubAgents {
			if err := ensureSubAgents(d); err != nil {
				return err
			}
		}
		loaded = []load.AgentResources{{Resources: r}}
	}
	suffix := ""
	if across {
		suffix = " across all agents"
	}

	if kind == resMcps {
		rows := []mcpRow{}
		for _, r := range loaded {
			for _, m := range r.Mcps {
				// The row's "type" is the CLI spelling, unlike the transport tag.
				kind := strings.ReplaceAll(string(m.Transport.Type), "_", "-")
				rows = append(rows, mcpRow{m.Name, m.Enabled, m.Transport, m.Timeout, m.Source, r.Agent, kind})
			}
		}
		log.Debugf("Found %d MCP servers%s", len(rows), suffix)
		if c.JSON {
			return output.JSON(c.Stdout, rows)
		}
		var cells [][]string
		for _, r := range rows {
			state := "no"
			if r.Enabled {
				state = "yes"
			}
			target := r.Transport.URL
			if r.Transport.Type == model.Stdio {
				target = strings.Join(append([]string{r.Transport.Command}, r.Transport.Args...), " ")
			}
			cells = append(cells, []string{r.Name, string(r.Agent), state, r.Type, truncate(target, 60)})
		}
		return printRows(c, "No MCP servers.", []string{"NAME", "AGENT", "ENABLED", "TRANSPORT", "TARGET"}, cells, across)
	}

	views := []subAgentView{}
	for _, r := range loaded {
		for _, s := range r.SubAgents {
			views = append(views, newSubAgentView(s, r.Agent))
		}
	}
	log.Debugf("Found %d sub-agents%s", len(views), suffix)
	if c.JSON {
		return output.JSON(c.Stdout, views)
	}
	var cells [][]string
	for _, v := range views {
		description := ""
		if v.Description != nil {
			description = *v.Description
		}
		cells = append(cells, []string{v.Name, string(v.Agent), truncate(description, 60)})
	}
	return printRows(c, "No sub-agents.", []string{"NAME", "AGENT", "DESCRIPTION"}, cells, across)
}

// printRows prints the table, dropping the AGENT column (the second) when the
// rows have no agent.
func printRows(c *Context, empty string, header []string, rows [][]string, withAgent bool) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(c.Stdout, empty)
		return err
	}
	table := append([][]string{header}, rows...)
	if !withAgent {
		for i, row := range table {
			table[i] = slices.Delete(row, 1, 2)
		}
	}
	_, err := fmt.Fprintln(c.Stdout, output.Table(table))
	return err
}

func truncate(text string, limit int) string {
	if r := []rune(text); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return text
}
