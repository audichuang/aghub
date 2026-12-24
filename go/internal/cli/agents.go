package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/settings"
)

func (a *app) agentsCmd() *cobra.Command {
	leaf := func(use, short string, args int, h handler) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args), RunE: a.run(h)}
	}
	return a.group(&cobra.Command{Use: "agents", Short: "Show or change which agents aghub manages"},
		leaf("list", "List all known agents and whether aghub manages them", 0, agentsList),
		leaf("enable <AGENTS>", "Turn one or more agents on (managed=true)", 1, stub),
		leaf("disable <AGENTS>", "Turn one or more agents off (managed=false)", 1, stub),
	)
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
