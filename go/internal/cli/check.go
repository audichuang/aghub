package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) checkCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check <RESOURCE>",
		Short: "Check installed skills for available updates",
		Long:  "Scope defaults to BOTH global and the current project, like the other diagnostics (`doctor`, `source list`, `source diff`); `-g` / `-p` still narrow it.\n\nOffline by default: remote sources report `uncheckable`/`network` with `checked: false`. Pass `--online` for a real update check.",
		Args:  resourceArgs(0, skillsOnly),
		RunE:  a.run(stub),
	}
	f := cmd.Flags()
	f.Bool("online", false, "Check upstream over the network: a tip preflight that downloads no objects, then a treeless fetch only when the tip moved. Default is offline (remote sources are reported `uncheckable`). Records the fetched tip as `refCommit` on global skills found up to date, so the next check can skip the fetch; offline and the project lock are never written")
	aliasFlag(cmd, "check-remote", "online")
	annotate(cmd, "online", visibleAlias, "check-remote")
	// Rust declares the value optional, but its empty default is not a valid
	// path: the flag without a value is a usage error in the oracle.
	var result string
	f.Var(checked{one: &result, check: nonEmpty}, "write-result", "Write a sidecar JSON summary (started/finished, counts, per-skill views). The sidecar never targets a lock or managed skill content. Omit PATH to use `$AGHUB_DATA_DIR/skill-check-last.json` (or the platform app data dir)")
	valued(cmd, "write-result", "[<PATH>]")
	argHelp(cmd, "<RESOURCE>", "Skills only", "skills")
	return cmd
}
