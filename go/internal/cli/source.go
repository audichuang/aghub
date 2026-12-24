package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) sourceCmd() *cobra.Command {
	leaf := func(use, short string, args int) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args), RunE: a.run(stub)}
	}
	ref := func(cmd *cobra.Command) {
		cmd.Flags().String("ref", "", "Branch/tag/commit")
		aliasFlag(cmd, "git-ref", "ref")
	}

	diff := leaf("diff <SOURCE>", "Show how a source's current content differs from your installed skills", 1)
	ref(diff)
	diff.Flags().Bool("online", false, "Accepted and ignored")
	hidden(diff, "online")

	sync := leaf("sync <SOURCE>", "Install skills from a git repo, and refresh ones already installed", 1)
	sync.Aliases = []string{"install"}
	ref(sync)
	f := sync.Flags()
	f.Bool("update", false, "Refresh outdated installed skills")
	f.Bool("install-missing", false, "Install missing skills for the agents selected by -a")
	// Comma-separated: split each value on "," when using it.
	f.StringArray("skill", nil, "Only act on these skills `NAME`")
	f.Bool("universal", false, "Deprecated no-op")
	hidden(sync, "universal")
	f.Bool("yes", false, "Actually install/update")

	rename := leaf("accept-rename <OLD_NAME> <NEW_NAME>", "Accept an upstream rename: install the new name and remove the old one", 2)
	ref(rename)
	rename.Flags().Bool("yes", false, "Actually commit the rename")

	return a.group(&cobra.Command{Use: "source", Short: "Install skills from a git repo, and manage the repos already installed from"},
		leaf("list", "List the git sources the installed skills came from", 0), diff, sync, rename)
}
