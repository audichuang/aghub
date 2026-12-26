package cli

// `delete skills`, and what the other removing commands share with it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skills"
)

func init() { skillCommands["delete"] = deleteSkill }

// skillEnv is what the skill flows need from the CLI.
func skillEnv(c *Context) manage.SkillEnv {
	return manage.SkillEnv{Log: c.Log(), Probe: func(agent model.AgentType) {
		if c.Verbose {
			logAvailability(c, agents.Get(agent))
		}
	}}
}

// skillMutation is what a skill write in the scope rooted at root ("" global)
// needs from the CLI.
func skillMutation(c *Context, root string) skills.Mutation { return skillEnv(c).Mutation(root) }

func skillRemover(c *Context, root string) skills.Remover { return skillEnv(c).Remover(root) }

func deleteSkill(c *Context, cmd *cobra.Command, args []string) error {
	name, f := args[1], cmd.Flags()
	yes, _ := f.GetBool("yes")
	dryRun, _ := f.GetBool("dry-run")
	allAgents, _ := f.GetBool("all-agents")
	preview := dryRun || !yes
	if !preview {
		c.hint(func() string { return copiesHint(c, resSkills, name) })
	}
	if !c.AgentList {
		if _, _, err := loadAgent(c); err != nil {
			return err
		}
		c.Log().Debugf("Removing skill '%s' (all_agents=%t, dry_run=%t)", name, allAgents, preview)
	}
	scope, err := c.Scope.WriteScope()
	if err != nil {
		return err
	}
	remover := skillRemover(c, scope.ProjectRoot)
	response, err := remover.Remove(skills.RemovalRequest{
		Name: name, Agents: c.Agents.List, DryRun: preview, AllAgents: allAgents, Plugins: manage.PluginRoots(remover.Log),
	})
	if err != nil {
		return err
	}
	if c.AgentList {
		view, err := response.Batch(name, preview)
		if err != nil {
			return err
		}
		texts := map[string]string{}
		for _, row := range view.Results {
			var answer removalAnswer
			if err := json.Unmarshal(row.Output, &answer); err != nil {
				return err
			}
			texts[row.Agent] = removalReport(name, answer, preview, allAgents)
		}
		return emitAgentView(c, view, func(agent string) string { return texts[agent] })
	}
	payload, err := response.Single(name, preview)
	if err != nil {
		return err
	}
	if c.JSON {
		err = output.JSON(c.Stdout, payload)
	} else {
		_, err = fmt.Fprint(c.Stdout, removalReport(name, removalAnswer{payload.RemovalView, payload.Error}, preview, allAgents))
	}
	if err != nil {
		return err
	}
	if !payload.Success {
		c.NoteAnswerOnStdout()
		if len(payload.Paths) == 0 {
			return errors.New("nothing was removed — see the report above")
		}
		return errors.New("the removal did not complete: some paths could not be deleted — see the report above")
	}
	return nil
}

type removalAnswer struct {
	skills.RemovalView
	PruneError string `json:"prune_error"`
}

// removalReport is what a skill removal says without --json.
func removalReport(name string, a removalAnswer, preview, allAgents bool) string {
	var out strings.Builder
	list := func(heading string, items []string) {
		out.WriteString(heading)
		for _, p := range items {
			out.WriteString("  " + paths.Native(p) + "\n")
		}
	}
	switch a.Outcome {
	case "kept":
		if !allAgents {
			return "skill '" + name + "' was NOT removed: this agent still reads it from a location shared with other agents (a .aghub master, " +
				"or a real directory in a shared slot). Name every holder in one -a list, or use --all-agents. A real directory in a " +
				"shared slot that git tracks (or cannot be asked about) is also kept; untrack it first with `git rm -r --cached <path>` " +
				"(--all-agents refuses it too).\n"
		}
		out.WriteString("skill '" + name + "' was NOT removed: the sweep across every agent took nothing, so it is all still on disk.\n")
		if len(a.Skipped) > 0 {
			list("left in place:\n", a.Skipped)
			out.WriteString("note: some of these are paths the sweep could not read, not necessarily copies of the skill — a whole " +
				"agent skills directory can appear here. Make them readable and re-run; `doctor --verify-links` names what still " +
				"holds the skill.\n")
		}
		return out.String()
	case "partial":
		switch {
		case len(a.Paths) > 0:
			out.WriteString("skill '" + name + "' was only PARTIALLY removed — see the warnings above for why each path could not be deleted.\n")
			list("removed:\n", a.Paths)
		case preview:
			out.WriteString("skill '" + name + "' would NOT be removed — see the warnings above for why.\n")
		default:
			out.WriteString("skill '" + name + "' was NOT removed: nothing was deleted — see the warnings above for why.\n")
		}
		if len(a.Skipped) > 0 {
			list("still there:\n", a.Skipped)
		}
		return out.String()
	}
	const nothing = "no installed files (nothing on disk to remove)"
	switch {
	case !a.Executed && preview:
		if len(a.Paths) == 0 {
			out.WriteString("would remove skill '" + name + "': " + nothing + "\n")
		} else {
			list("would remove skill '"+name+"':\n", a.Paths)
		}
		out.WriteString("re-run with --yes to remove\n")
	case !a.Executed:
		out.WriteString("skill '" + name + "': nothing to remove\n")
	case len(a.Paths) == 0:
		out.WriteString("removed skill '" + name + "': " + nothing + "\n")
	default:
		list("removed skill '"+name+"':\n", a.Paths)
	}
	if len(a.Skipped) > 0 {
		list("kept (shared with other agents):\n", a.Skipped)
		out.WriteString("note: the Master listed above is NOT removed: another agent still reads it. It goes with its last holder — " +
			"name every holder in one -a list, or use --all-agents (also the way to reinstall a fresh copy, since `source sync` " +
			"will not overwrite an existing Master). Do not delete it by hand; `doctor --verify-links` names who still holds the skill.\n")
	}
	if a.PruneError != "" {
		out.WriteString("lock prune failed: " + a.PruneError + "\n")
	}
	return out.String()
}
