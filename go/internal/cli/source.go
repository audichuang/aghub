package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) sourceCmd() *cobra.Command {
	leaf := func(use, short string, args int) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args), RunE: a.run(stub)}
	}
	ref := func(cmd *cobra.Command, usage string) {
		cmd.Flags().String("ref", "", usage)
		valued(cmd, "ref", "<GIT_REF>")
		aliasFlag(cmd, "git-ref", "ref")
	}

	diff := leaf("diff <SOURCE>", "Show how a source's current content differs from your installed skills", 1)
	diff.Long = "ALWAYS fetches over the network — there is no offline mode, unlike `check`, which is offline by default. Private repos read GIT_PASSWORD (any host) or GITHUB_TOKEN (github.com https-only) from the environment, else your git credential helper (e.g. `gh auth login`). In a sandbox with no egress this fails; that is expected."
	argHelp(diff, "<SOURCE>", "Repo the skills came from: `owner/repo`, an https git URL, or a source id from `source list`")
	ref(diff, "Branch/tag/commit to compare against (defaults to each skill's locked ref)")
	diff.Flags().Bool("online", false, "Accepted and ignored")
	hidden(diff, "online")

	sync := leaf("sync <SOURCE>", "Install skills from a git repo, and refresh ones already installed", 1)
	sync.Aliases = []string{"install"}
	sync.Annotations = map[string]string{visibleAlias: "install"}
	sync.Long = "This is also the INSTALL entry point — there is no separate `source add`. Neither --install-missing nor --update means \"report only\": both preview unless --yes is passed, and --yes with NEITHER is refused. Private repos read GIT_PASSWORD (any host) or GITHUB_TOKEN (github.com only) from the environment, else your git credential helper (e.g. `gh auth login`). Runnable examples are at the end of this help."
	sync.Example = `  aghub-cli -p source sync <owner/repo> --install-missing --yes
  aghub-cli -p source sync <owner/repo> --skill <name> --install-missing --yes`
	argHelp(sync, "<SOURCE>", "Repo to sync from: `owner/repo`, an https git URL, or a source id from `source list`")
	ref(sync, "Branch/tag/commit to fetch (defaults to each skill's locked ref)")
	f := sync.Flags()
	f.Bool("update", false, "Refresh outdated installed skills in the selected scope. Updates replace the scoped Master and resync existing referrers; `-a/--agent` does not narrow update targets (it applies to install/relink actions only)")
	f.Bool("install-missing", false, "Install missing skills, or idempotently repair explicitly named skills, for the roster selected by `-a/--agent`")
	// Comma-separated: split each value on "," when using it.
	f.StringArray("skill", nil, "Only act on these skills (comma-separated names, as shown in the NAME column of `source diff`). Narrows the overview and both --install-missing and --update; unknown names are reported. With --install-missing it ENSURES each named skill is linked for the target agent(s) even when already installed (idempotent repair) — combine with `-a all` to (re)link a named skill across every supported agent. Without it, every matching skill in the source is targeted")
	valued(sync, "skill", "<NAME>")
	f.Bool("universal", false, "Deprecated no-op")
	hidden(sync, "universal")
	f.Bool("yes", false, "Actually install/update. Without it sync only previews")

	rename := leaf("accept-rename <OLD_NAME> <NEW_NAME>", "Accept an upstream rename: install the new name and remove the old one as a single transaction (rolls back on any failure)", 2)
	argHelp(rename, "<OLD_NAME>", "Locked name of the skill that was renamed upstream — the `previousName` of a `renamed` row in `source diff --json`")
	argHelp(rename, "<NEW_NAME>", "New upstream name — the `name` of that same `renamed` row (`check --online` calls the same value `newName`)")
	ref(rename, "Branch/tag/commit to read the new name from (defaults to the locked ref)")
	rename.Flags().Bool("yes", false, "Actually commit the rename. Without it accept-rename only previews")

	return a.group(&cobra.Command{Use: "source", Short: "Install skills from a git repo, and manage the repos already installed from. `source sync` (alias `install`) is the install entry point"},
		leaf("list", "List the git sources the installed skills came from", 0), diff, sync, rename)
}
