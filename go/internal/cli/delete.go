package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) deleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <RESOURCE> <NAME>",
		Short: "Delete a resource permanently",
		Long:  "SIDE EFFECT (skills, committed runs only): after removing the skill, this reconciles the WHOLE scope's lock against disk, so it also drops lock entries for OTHER skills that are no longer on disk. Committed runs report those keys as `pruned_lock_entries` in `--json`; the PREVIEW discloses the same keys under `would_prune_lock_entries` — a separate key on purpose, so a preview can never read as \"these were dropped\".\n\nRead `outcome`, not `dry_run`/`executed`: `preview` | `removed` | `absent` | `partial` | `kept`. `kept` means nothing was removed and the skill is still there. A PREVIEW shows it for a single-agent delete that `--yes` would refuse, and `--yes` then exits 1 and names what stayed: an agent outside the request still reads the skill from a location shared with other agents (a `.aghub/<name>` master, a real directory in a shared slot such as `.agents/skills`, or a private real directory reached through another agent's symlinked skills root), a symlink from an agent outside the request still points at it, or git tracks the real directory in the shared slot (untrack it first with `git rm -r --cached <path>`; `--all-agents` refuses it too, and so does a directory git cannot be asked about). An `--all-agents` sweep that could not clear everything holding the skill previews `kept` (`success: true` AND THE SKILL IS STILL THERE; `skipped` names what stays) and its `--yes` refuses with exit 1 — e.g. while a disabled agent's link still holds the Master (name that agent in `-a` to consent).",
		Args:  resourceArgs(1, anyResource),
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("all-agents", false, "For skills: remove it from EVERY agent, not just --agent, and take the `.aghub/<name>` master even when no agent links to it (destructive; still needs --yes)")
	f.Bool("dry-run", false, "Force a preview even when --yes is also passed. Delete already previews without --yes, so this only matters alongside it")
	f.BoolP("yes", "y", false, "Actually perform the removal. Without it delete only previews (applies to both skills and MCP servers)")
	argHelp(cmd, "<RESOURCE>", "", "skills", "mcps", "sub-agents")
	return cmd
}
