package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/settings"
)

func (a *app) agentsCmd() *cobra.Command {
	toggle := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{
			Use:   use,
			Short: short,
			Long:  "Reversible preference toggle (no preview / `--yes` needed). `-a all`, `source sync -a all`, repair, rename, and delete-from-all skip unmanaged agents.",
			Args:  cobra.ExactArgs(1),
			RunE:  a.run(func(c *Context, args []string) error { return setManaged(c, args[0], strings.HasPrefix(use, "enable")) }),
		}
		return argHelp(cmd, "<AGENTS>", "Agent id, alias, comma-separated list, or 'all'")
	}
	return a.group(&cobra.Command{Use: "agents", Short: "Show or change which agents aghub manages (the selection `-a all` and other fan-outs read)"},
		&cobra.Command{Use: "list", Short: "List all known agents and whether aghub manages them", Args: cobra.NoArgs, RunE: a.run(agentsList)},
		toggle("enable <AGENTS>", "Turn one or more agents on (managed=true)"),
		toggle("disable <AGENTS>", "Turn one or more agents off (managed=false)"),
	)
}

// setManaged turns the named agents on or off, keeping every other choice.
func setManaged(c *Context, spec string, managed bool) error {
	selection, err := model.ParseAgentSelection(spec)
	if err != nil {
		return fmt.Errorf("invalid agents: %w", err)
	}
	named := selection.List
	if selection.All {
		named = model.AllAgents
	}
	if err := settings.SetManaged(named, managed); err != nil {
		return err
	}
	return agentsList(c, nil)
}

func agentsList(c *Context, _ []string) error {
	disabled, configured, err := settings.ReadDisabled()
	if err != nil {
		return err
	}
	type row struct {
		ID          model.AgentType `json:"id"`
		DisplayName string          `json:"display_name"`
		Managed     bool            `json:"managed"`
	}
	var rows []row
	for _, d := range agents.All {
		rows = append(rows, row{d.ID, d.DisplayName, !slices.Contains(disabled, d.ID)})
	}
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			Configured bool  `json:"configured"`
			Agents     []row `json:"agents"`
		}{configured, rows})
	}
	table := [][]string{{"ID", "NAME", "MANAGED"}}
	for _, r := range rows {
		managed := "no"
		if r.Managed {
			managed = "yes"
		}
		table = append(table, []string{string(r.ID), r.DisplayName, managed})
	}
	_, err = fmt.Fprintln(c.Stdout, output.Table(table))
	return err
}
