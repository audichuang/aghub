package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/paths"
)

func (a *app) deleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <RESOURCE> <NAME>",
		Short: "Delete a resource permanently",
		Long:  "SIDE EFFECT (skills, committed runs only): after removing the skill, this reconciles the WHOLE scope's lock against disk, so it also drops lock entries for OTHER skills that are no longer on disk. Committed runs report those keys as `pruned_lock_entries` in `--json`; the PREVIEW discloses the same keys under `would_prune_lock_entries` — a separate key on purpose, so a preview can never read as \"these were dropped\".\n\nRead `outcome`, not `dry_run`/`executed`: `preview` | `removed` | `absent` | `partial` | `kept`. `kept` means nothing was removed and the skill is still there. A PREVIEW shows it for a single-agent delete that `--yes` would refuse, and `--yes` then exits 1 and names what stayed: an agent outside the request still reads the skill from a location shared with other agents (a `.aghub/<name>` master, a real directory in a shared slot such as `.agents/skills`, or a private real directory reached through another agent's symlinked skills root), a symlink from an agent outside the request still points at it, or git tracks the real directory in the shared slot (untrack it first with `git rm -r --cached <path>`; `--all-agents` refuses it too, and so does a directory git cannot be asked about). An `--all-agents` sweep that could not clear everything holding the skill previews `kept` (`success: true` AND THE SKILL IS STILL THERE; `skipped` names what stays) and its `--yes` refuses with exit 1 — e.g. while a disabled agent's link still holds the Master (name that agent in `-a` to consent).",
		Args:  resourceArgs(1, anyResource),
	}
	a.write(cmd, func(c *Context, args []string) error { return runDelete(c, cmd, resourceNames[args[0]], args[1]) })
	f := cmd.Flags()
	f.Bool("all-agents", false, "For skills: remove it from EVERY agent, not just --agent, and take the `.aghub/<name>` master even when no agent links to it (destructive; still needs --yes)")
	f.Bool("dry-run", false, "Force a preview even when --yes is also passed. Delete already previews without --yes, so this only matters alongside it")
	f.BoolP("yes", "y", false, "Actually perform the removal. Without it delete only previews (applies to both skills and MCP servers)")
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}

func runDelete(c *Context, cmd *cobra.Command, kind resource, name string) error {
	if yes, _ := cmd.Flags().GetBool("yes"); yes {
		c.hint(func() string { return copiesHint(c, kind, name) })
	}
	write := func(c *Context, m *manage.Manager) (outcome, error) { return deleteOne(c, cmd, m, kind, name) }
	if !c.AgentList {
		return runSingle(c, write)
	}
	return runListed(c, false, nil, write)
}

func deleteOne(c *Context, cmd *cobra.Command, m *manage.Manager, kind resource, name string) (outcome, error) {
	var none outcome
	log := c.Log()
	f := cmd.Flags()
	yes, _ := f.GetBool("yes")
	dryRun, _ := f.GetBool("dry-run")
	dryRun = dryRun || !yes

	var removal manage.Removal
	var err error
	var word, target string
	if kind == resMcps {
		word, target = "mcp", "the agent's MCP config entry"
		log.Debugf("Removing MCP server '%s' (dry_run=%t)", name, dryRun)
		removal, err = m.RemoveMCPSparing(name, dryRun, c.Agents.List)
	} else {
		word, target = "sub-agent", "the sub-agent's markdown file"
		if all, _ := f.GetBool("all-agents"); all {
			return none, errors.New("--all-agents is not valid for sub-agents")
		}
		log.Debugf("Removing sub-agent '%s' (dry_run=%t)", name, dryRun)
		removal, err = m.RemoveSubAgent(name, dryRun)
	}
	// Deleting what is gone is a success.
	if manage.IsNotFound(err) {
		removal, err = manage.Removal{Absent: true}, nil
	}
	if err != nil {
		return none, err
	}
	return outcome{removal.View(dryRun, word, name), removalText(removal, dryRun, word, name, target)}, nil
}

// removalText says how to commit a preview, and never offers that for a commit
// that found nothing.
func removalText(r manage.Removal, preview bool, word, name, target string) string {
	verb, listed := "removed", fmt.Sprintf("removed %s '%s':\n", word, name)
	switch {
	case !r.Executed && !preview:
		return fmt.Sprintf("%s '%s': nothing to remove\n", word, name)
	case !r.Executed:
		verb, listed = "would remove", fmt.Sprintf("would remove %s '%s':\n", word, name)
	}
	text := fmt.Sprintf("%s %s '%s': %s\n", verb, word, name, target)
	if len(r.Paths) > 0 {
		text = listed
		for _, p := range r.Paths {
			text += "  " + paths.Native(p) + "\n"
		}
	}
	if !r.Executed {
		text += "re-run with --yes to remove\n"
	}
	return text
}
