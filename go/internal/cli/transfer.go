package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

func (a *app) transferCmd() *cobra.Command {
	leaf := func(use, short string) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs}
		sourceFlags(cmd, "copy")
		var to []string
		cmd.RunE = a.run(func(c *Context, args []string) error {
			return runTransfer(c, cmd, use, to)
		})
		cmd.Flags().Var(checked{list: &to, check: isAgent}, "to", "Target agent (repeatable) to copy the resource into. At least one is required — a transfer to no destinations is meaningless (the core guard rejects it too; this just fails fast at parse with a usage error)")
		valued(cmd, "to", "<TO>...")
		greedy(cmd, "to")
		require(cmd, "to")
		return cmd
	}
	return a.group(&cobra.Command{Use: "transfer", Short: "Copy a resource from one agent into one or more target agents"},
		leaf("skill", "Copy a skill from one agent into one or more target agents"),
		leaf("mcp", "Copy an MCP server from one agent into one or more target agents"),
		leaf("sub-agent", "Copy a sub-agent from one agent into one or more target agents"),
	)
}

// sourceFlags declares what transfer and reconcile share.
func sourceFlags(cmd *cobra.Command, verb string) {
	var from string
	cmd.Flags().Var(checked{one: &from, check: isAgent}, "from-agent", "Source agent the resource is read from")
	cmd.Flags().String("name", "", "Name of the resource to "+verb)
	require(cmd, "from-agent", "name")
}

// resourceKinds is what a refusal calls each leaf of transfer and reconcile.
var resourceKinds = map[string]string{"skill": "skill", "mcp": "MCP server", "sub-agent": "sub-agent"}

// transferSource resolves --from-agent and --name in the one scope written.
func transferSource(c *Context, cmd *cobra.Command, leaf string) (manage.Locator, error) {
	name, _ := cmd.Flags().GetString("name")
	source := manage.Locator{Name: name}
	// -p outside a project: the source cannot be there.
	if c.Scope.Kind() == model.ProjectOnly {
		if source.Root = c.Scope.ProjectRoot(); source.Root == "" {
			return source, model.ResourceNotFound(resourceKinds[leaf], name)
		}
	}
	var err error
	source.Agent, err = model.ParseAgent(cmd.Flags().Lookup("from-agent").Value.String())
	return source, err
}

// agentIDs parses values the flags already validated.
func agentIDs(values []string) []model.AgentType {
	ids := []model.AgentType{}
	for _, v := range values {
		id, _ := model.ParseAgent(v)
		ids = append(ids, id)
	}
	return ids
}

func runTransfer(c *Context, cmd *cobra.Command, leaf string, to []string) error {
	source, err := transferSource(c, cmd, leaf)
	if err != nil {
		return err
	}
	var destinations []manage.Target
	for _, id := range agentIDs(to) {
		destinations = append(destinations, manage.Target{Agent: id, Root: source.Root})
	}
	var view manage.BatchView
	switch leaf {
	case "skill":
		view, err = transferSkill(c, source, destinations)
	case "sub-agent":
		view, err = manage.TransferSubAgent(source, destinations, c.Log())
	default:
		view, err = manage.TransferMCP(source, destinations, c.Log())
	}
	if err != nil {
		return err
	}
	return emitOperations(c, view)
}

// emitOperations prints the rows of a transfer or reconcile.
func emitOperations(c *Context, view manage.BatchView) error {
	if c.JSON {
		if err := output.JSON(c.Stdout, view); err != nil {
			return err
		}
	} else {
		rows := [][]string{{"AGENT", "ACTION", "OK", "ERROR"}}
		for _, r := range view.Results {
			ok, message := "yes", ""
			if !r.Success {
				ok = "no"
			}
			if r.Error != nil {
				message = *r.Error
			}
			rows = append(rows, []string{r.Agent, r.Action, ok, message})
		}
		fmt.Fprintln(c.Stdout, output.Table(rows))
		fmt.Fprintf(c.Stderr, "%d succeeded, %d failed\n", view.SuccessCount, view.FailedCount)
	}
	if view.FailedCount > 0 {
		c.NoteAnswerOnStdout()
		return fmt.Errorf("%d of %d operations failed", view.FailedCount, len(view.Results))
	}
	return nil
}
