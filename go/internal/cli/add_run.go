package cli

// The frame add, update, delete, enable and disable share: one agent, or an
// --agent list under the batch policy.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// skillCommands is the skills half of the write commands, by command path
// ("add", "transfer skill"). The skills port registers them from its own file;
// an absent one is not ported yet.
var skillCommands = map[string]func(c *Context, cmd *cobra.Command, args []string) error{}

func runSkillCommand(c *Context, cmd *cobra.Command, args []string) error {
	if h := skillCommands[c.Path]; h != nil {
		return h(c, cmd, args)
	}
	return stub(c, args)
}

// write is the RunE of a command on `<RESOURCE>`.
func (a *app) write(cmd *cobra.Command, h handler) {
	cmd.RunE = a.run(func(c *Context, args []string) error {
		if resourceNames[args[0]] == resSkills {
			return runSkillCommand(c, cmd, args)
		}
		return h(c, args)
	})
}

// outcome is what one agent's run prints: the --json payload and the prose.
type outcome struct {
	payload any
	text    string
}

type agentWrite func(c *Context, m *manage.Manager) (outcome, error)

// loadManager reads one agent's config, with the -v commentary of the Rust CLI.
func loadManager(c *Context, id model.AgentType) (*manage.Manager, error) {
	_, res, err := loadAgentFor(c, id)
	if err != nil {
		return nil, err
	}
	m := manage.New(id, c.Scope.ProjectRoot(), c.Log())
	m.Res = res
	return m, nil
}

func runSingle(c *Context, write agentWrite) error {
	m, err := loadManager(c, c.Agents.List[0])
	if err != nil {
		return err
	}
	out, err := write(c, m)
	if err != nil {
		return err
	}
	if c.JSON {
		return output.JSON(c.Stdout, out.payload)
	}
	fmt.Fprint(c.Stdout, out.text)
	return nil
}

// runRow is one agent of a list; texts collects what each row says.
func runRow(c *Context, id model.AgentType, write agentWrite, texts map[string]string) (any, error) {
	c.Log().Debugf("Running for agent: %s", id)
	m, err := loadManager(c, id)
	if err != nil {
		return nil, err
	}
	out, err := write(c, m)
	if err != nil {
		return nil, err
	}
	texts[string(id)] = out.text
	return out.payload, nil
}

// runListed is a list of update, delete, enable or disable: a row fails with
// the whole cause chain.
func runListed(c *Context, toggle bool, transport *model.McpTransport, write agentWrite) error {
	texts := map[string]string{}
	view, err := batch.RunMCP(c.Agents.List, c.Scope.Kind(), toggle, transport, func(id model.AgentType) (any, error) {
		payload, err := runRow(c, id, write, texts)
		if err != nil {
			return nil, errors.New(strings.Join(errorChain(err), ": "))
		}
		return payload, nil
	})
	if err != nil {
		return err
	}
	return emitAgentView(c, view, func(agent string) string { return texts[agent] })
}

// emitAgentView prints the multi-agent envelope; text is what a successful
// row's payload reads as.
func emitAgentView(c *Context, view batch.AgentView, text func(agent string) string) error {
	if c.JSON {
		if err := output.JSON(c.Stdout, view); err != nil {
			return err
		}
	} else {
		kept := 0
		for _, row := range view.Results {
			if !row.OK {
				fmt.Fprintf(c.Stdout, "%s: FAILED — %s\n", row.Agent, *row.Error)
				continue
			}
			var answer struct{ Outcome string }
			if json.Unmarshal(row.Output, &answer) == nil && answer.Outcome == "kept" {
				kept++
			}
			fmt.Fprintf(c.Stdout, "%s: %s", row.Agent, text(row.Agent))
		}
		if kept > 0 {
			fmt.Fprintf(c.Stdout, "%d ok, %d kept (nothing removed), %d failed\n",
				view.SuccessCount-kept, kept, view.FailedCount)
		} else {
			fmt.Fprintf(c.Stdout, "%d ok, %d failed\n", view.SuccessCount, view.FailedCount)
		}
	}
	if view.FailedCount > 0 {
		c.NoteAnswerOnStdout()
		return fmt.Errorf("%d of %d agent(s) failed", view.FailedCount, len(view.Results))
	}
	return nil
}

// flagText is nil for a flag that was not given.
func flagText(cmd *cobra.Command, name string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	v := cmd.Flags().Lookup(name).Value.String()
	return &v
}
