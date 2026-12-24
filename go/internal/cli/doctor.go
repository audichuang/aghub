package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) doctorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose installed skills: source, on-disk master, and lock health (read-only). Scope -g/-p/--all; default spans global + project",
		Args:  cobra.NoArgs,
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("verify-links", false, "Verify each selected agent's skill referrer against the Master. Supports one id, a comma-separated roster, or `-a all`")
	f.Bool("fail-on-issues", false, "Exit non-zero when any issue is found, so `doctor` can gate a script or a CI step. Opt-in: the default exit code is unchanged.\n\nCounts BOTH axes: an actionable `health` — `orphan-lock` (a lock entry with no master on disk), `invalid-skill` (a master whose SKILL.md does not parse) or `master-is-symlink` (the store must hold the skill's own bytes; `repair` refuses it, so replace it with a real directory by hand) — and, with `--verify-links`, any per-agent referrer problem.\n\nNot counted, because they are correct resting states: `untracked` (a master placed by hand, with no lock entry), `withheld` (not granted to that agent) and `unsupported` (the agent cannot hold a skill).")
	return cmd
}
