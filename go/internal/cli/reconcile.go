package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

func (a *app) reconcileCmd() *cobra.Command {
	leaf := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs}
		sourceFlags(cmd, "reconcile")
		var add, remove []string
		cmd.RunE = a.run(func(c *Context, args []string) error {
			return runReconcile(c, cmd, use, agentIDs(add), agentIDs(remove))
		})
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

func runReconcile(c *Context, cmd *cobra.Command, leaf string, add, remove []model.AgentType) error {
	if len(add) == 0 && len(remove) == 0 {
		return errors.New("reconcile needs at least one --add <agent> or --remove <agent>; -a/--agent is ignored " +
			"by reconcile (it names the desired agent set, not a target)")
	}
	source, err := transferSource(c, cmd, leaf)
	if err != nil {
		return err
	}
	preview, run := manage.ReconcileMCPPreview, manage.ReconcileMCP
	switch leaf {
	case "sub-agent":
		preview, run = manage.ReconcileSubAgentPreview, manage.ReconcileSubAgent
	case "skill":
		preview = func(source manage.Locator, add, remove []model.AgentType, _ output.Log) error {
			return previewReconcileSkill(c, source, add, remove)
		}
		run = func(source manage.Locator, add, remove []model.AgentType, confirm bool, _ output.Log) (manage.BatchView, error) {
			return reconcileSkill(c, source, add, remove, confirm)
		}
	}
	yes, _ := cmd.Flags().GetBool("yes")
	// Removing needs --yes; adding alone runs like a transfer.
	if dry, _ := cmd.Flags().GetBool("dry-run"); dry || len(remove) > 0 && !yes {
		// What the commit would refuse, the preview refuses too.
		if err := preview(source, add, remove, c.Log()); err != nil {
			return err
		}
		return emitReconcilePreview(c, source.Name, add, remove)
	}
	view, err := run(source, add, remove, yes, c.Log())
	if err != nil {
		return err
	}
	return emitOperations(c, view)
}

func emitReconcilePreview(c *Context, name string, add, remove []model.AgentType) error {
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			DryRun bool              `json:"dry_run"`
			Name   string            `json:"name"`
			Add    []model.AgentType `json:"add"`
			Remove []model.AgentType `json:"remove"`
		}{true, name, add, remove})
	}
	list := func(verb, preposition string, ids []model.AgentType) {
		if len(ids) == 0 {
			return
		}
		names := make([]string, len(ids))
		for i, id := range ids {
			names[i] = string(id)
		}
		fmt.Fprintf(c.Stdout, "dry-run: would %s '%s' %s: %s\n", verb, name, preposition, strings.Join(names, ", "))
	}
	list("add", "to", add)
	list("remove", "from", remove)
	fmt.Fprintln(c.Stderr, "pass --yes to apply")
	return nil
}
