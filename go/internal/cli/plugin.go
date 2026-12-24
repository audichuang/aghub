package cli

import (
	"github.com/spf13/cobra"
)

func (a *app) pluginCmd() *cobra.Command {
	leaf := func(use, short string, args cobra.PositionalArgs) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: a.run(stub)}
	}
	scopes := []string{"global", "project", "local", "managed"}
	scoped := func(cmd *cobra.Command, def string) *cobra.Command {
		value := def
		cmd.Flags().Var(checked{one: &value, check: oneOf(scopes...)},
			"scope", "")
		valued(cmd, "scope", "<SCOPE>", scopes...)
		return cmd
	}

	list := leaf("list", "List installed plugins; pass --available to also show marketplace catalog", cobra.NoArgs)
	list.Flags().Bool("available", false, "Include plugins available in configured marketplaces")
	uninstall := scoped(leaf("uninstall <PLUGIN_ID>", "Uninstall a plugin", cobra.ExactArgs(1)), "global")
	uninstall.Flags().Bool("keep-data", false, "Preserve the plugin's persistent data directory")
	uninstall.Flags().Bool("prune", false, "Also remove auto-installed dependencies that are no longer needed")
	prune := scoped(leaf("prune", "Remove auto-installed dependencies that are no longer needed", cobra.NoArgs), "global")
	prune.Flags().Bool("dry-run", false, "List what would be removed without removing")

	add := scoped(leaf("add <SOURCE>", "Add a marketplace (owner/repo, git URL, local path, or marketplace.json URL)", cobra.ExactArgs(1)), "global")
	add.Flags().StringArray("sparse", nil, "Limit checkout to specific directories via git sparse-checkout (for monorepos). Example: --sparse .claude-plugin plugins")
	valued(add, "sparse", "<PATHS>...")
	greedy(add, "sparse")
	marketplace := a.group(&cobra.Command{Use: "marketplace", Short: "Manage plugin marketplaces"},
		leaf("list", "List configured marketplaces", cobra.NoArgs),
		add,
		leaf("remove <NAME>", "Remove a marketplace by name", cobra.ExactArgs(1)),
		leaf("update [NAME]", "Refresh marketplaces (no name = refresh all)", cobra.MaximumNArgs(1)),
	)

	return a.group(&cobra.Command{Use: "plugin", Short: "Manage Claude Code plugins"},
		list,
		scoped(leaf("install <PLUGIN_ID>", `Install a plugin (e.g. "frontend-design@claude-plugins-official")`, cobra.ExactArgs(1)), "global"),
		uninstall,
		scoped(leaf("update <PLUGIN_ID>", "Update a plugin to its latest version (restart required to apply)", cobra.ExactArgs(1)), "global"),
		scoped(leaf("enable <PLUGIN_ID>", "Enable a plugin (optionally in a specific scope)", cobra.ExactArgs(1)), ""),
		scoped(leaf("disable <PLUGIN_ID>", "Disable a plugin (optionally in a specific scope)", cobra.ExactArgs(1)), ""),
		prune,
		leaf("validate <PATH>", "Validate a plugin or marketplace manifest at the given path", pathArg),
		marketplace,
	)
}
