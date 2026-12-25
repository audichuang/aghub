package cli

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/plugins"
)

func (a *app) pluginCmd() *cobra.Command {
	leaf := func(use, short string, args cobra.PositionalArgs, run handler) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: a.run(run)}
	}
	// change is a mutation; --json is refused before anything runs.
	change := func(use, short string, args cobra.PositionalArgs, run handler) *cobra.Command {
		return leaf(use, short, args, func(c *Context, args []string) error {
			if c.JSON {
				return errPluginJSON
			}
			return run(c, args)
		})
	}
	// byID is a mutation that takes a PLUGIN_ID.
	byID := func(use, short string, run func(*Context, plugins.ID) error) *cobra.Command {
		return change(use, short, cobra.ExactArgs(1), func(c *Context, args []string) error {
			id, err := plugins.ParseID(args[0])
			if err != nil {
				return &model.ContextError{Context: "Invalid plugin ID: " + args[0], Cause: err}
			}
			return run(c, id)
		})
	}
	scopes := []string{"global", "project", "local", "managed"}
	// scoped gives cmd a --scope that run reads from the returned variable.
	scoped := func(cmd *cobra.Command, value *plugins.InstallScope) {
		cmd.Flags().Var(checked{one: (*string)(value), check: oneOf(scopes...)}, "scope", "")
		valued(cmd, "scope", "<SCOPE>", scopes...)
	}

	list := leaf("list", "List installed plugins; pass --available to also show marketplace catalog", cobra.NoArgs, nil)
	available := list.Flags().Bool("available", false, "Include plugins available in configured marketplaces")
	list.RunE = a.run(func(c *Context, _ []string) error {
		if *available {
			return listAvailable(c)
		}
		return listInstalled(c)
	})

	installScope := plugins.ScopeGlobal
	install := byID("install <PLUGIN_ID>", `Install a plugin (e.g. "frontend-design@claude-plugins-official")`,
		func(c *Context, id plugins.ID) error { return installPlugin(c, id, installScope) })
	scoped(install, &installScope)

	uninstallScope := plugins.ScopeGlobal
	var keepData, pruneToo *bool
	uninstall := byID("uninstall <PLUGIN_ID>", "Uninstall a plugin", func(c *Context, id plugins.ID) error {
		return uninstallPlugin(c, id, uninstallScope, *keepData, *pruneToo)
	})
	scoped(uninstall, &uninstallScope)
	keepData = uninstall.Flags().Bool("keep-data", false, "Preserve the plugin's persistent data directory")
	pruneToo = uninstall.Flags().Bool("prune", false, "Also remove auto-installed dependencies that are no longer needed")

	updateScope := plugins.ScopeGlobal
	update := byID("update <PLUGIN_ID>", "Update a plugin to its latest version (restart required to apply)",
		func(c *Context, id plugins.ID) error { return updatePlugin(c, id, updateScope) })
	scoped(update, &updateScope)

	// No default: claude then picks the scope.
	var enableScope, disableScope plugins.InstallScope
	enable := byID("enable <PLUGIN_ID>", "Enable a plugin (optionally in a specific scope)",
		func(c *Context, id plugins.ID) error {
			return togglePlugin(c, id, enableScope, (*plugins.Manager).Enable, "Enabled")
		})
	scoped(enable, &enableScope)
	disable := byID("disable <PLUGIN_ID>", "Disable a plugin (optionally in a specific scope)",
		func(c *Context, id plugins.ID) error {
			return togglePlugin(c, id, disableScope, (*plugins.Manager).Disable, "Disabled")
		})
	scoped(disable, &disableScope)

	pruneScope := plugins.ScopeGlobal
	var dryRun *bool
	prune := change("prune", "Remove auto-installed dependencies that are no longer needed", cobra.NoArgs,
		func(c *Context, _ []string) error { return prunePlugins(c, pruneScope, *dryRun) })
	scoped(prune, &pruneScope)
	dryRun = prune.Flags().Bool("dry-run", false, "List what would be removed without removing")

	addScope := plugins.ScopeGlobal
	var sparse *[]string
	var addArchive, updateArchive *string
	add := change("add <SOURCE>", "Add a marketplace (owner/repo, git URL, local path, or marketplace.json URL)",
		cobra.ExactArgs(1), func(c *Context, args []string) error {
			return addMarketplace(c, args[0], addScope, *sparse, *addArchive)
		})
	scoped(add, &addScope)
	sparse = add.Flags().StringArray("sparse", nil, "Limit checkout to specific directories via git sparse-checkout (for monorepos). Example: --sparse .claude-plugin plugins")
	valued(add, "sparse", "<PATHS>...")
	greedy(add, "sparse")
	addArchive = archiveFlag(add)

	refresh := change("update [NAME]", "Refresh marketplaces (no name = refresh all)", cobra.MaximumNArgs(1),
		func(c *Context, args []string) error { return updateMarketplaces(c, args, *updateArchive) })
	updateArchive = archiveFlag(refresh)

	marketplace := a.group(&cobra.Command{Use: "marketplace", Short: "Manage plugin marketplaces"},
		leaf("list", "List configured marketplaces", cobra.NoArgs, listMarketplaces),
		add,
		change("remove <NAME>", "Remove a marketplace by name", cobra.ExactArgs(1), removeMarketplace),
		refresh,
	)

	return a.group(&cobra.Command{Use: "plugin", Short: "Manage Claude Code plugins"},
		list, install, uninstall, update, enable, disable, prune,
		change("validate <PATH>", "Validate a plugin or marketplace manifest at the given path", pathArg, validatePlugin),
		marketplace,
	)
}

// The last resort of a network that only lets a browser download (Go only).
const pluginArchiveHelp = "Read the repository ZIP downloaded with a browser instead of fetching it; needs no git"

func archiveFlag(cmd *cobra.Command) *string {
	value := cmd.Flags().String("archive", "", pluginArchiveHelp)
	valued(cmd, "archive", "<ZIP>")
	return value
}

// `--json` reaches every plugin action but only the two listings have a JSON
// form; refusing beats prose on a zero exit.
var errPluginJSON = errors.New("--json is supported only by `plugin list` and `plugin " +
	"marketplace list`; this action prints a human-readable result")

func newPluginManager(c *Context) (*plugins.Manager, error) {
	manager, err := plugins.NewManager(c.Log())
	if err != nil {
		return nil, &model.ContextError{
			Context: "Failed to initialize plugin manager. Is Claude Code installed?", Cause: err,
		}
	}
	return manager, nil
}

// apply runs a claude operation that may need git, and prints what the user
// should know about how it went.
func apply(c *Context, req plugins.Request) (plugins.Result, error) {
	installer, err := plugins.NewInstaller(plugins.NewSystemGit(), c.Log())
	if err != nil {
		return plugins.Result{}, err
	}
	installer.Token = sourceToken
	out, err := installer.Apply(req)
	for _, note := range out.Notes {
		fmt.Fprintln(c.Stdout, note)
	}
	return out, err
}

func installPlugin(c *Context, id plugins.ID, scope plugins.InstallScope) error {
	out, err := apply(c, plugins.Request{Op: plugins.OpInstall, ID: id, Scope: scope})
	info := out.Info
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Installed %s %s (%s scope) at %s\n", id, info.Version, scope, info.InstallPath)
	return nil
}

func updatePlugin(c *Context, id plugins.ID, scope plugins.InstallScope) error {
	out, err := apply(c, plugins.Request{Op: plugins.OpUpdate, ID: id, Scope: scope})
	info := out.Info
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Updated %s to %s (%s scope) — restart Claude Code to apply\n", id, info.Version, scope)
	return nil
}

// claudeDo runs one claude command and prints done when it succeeds.
func claudeDo(c *Context, done string, run func(*plugins.CLI) error) error {
	cli, err := plugins.NewCLI(c.Log())
	if err != nil {
		return err
	}
	if err := run(cli); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, done)
	return nil
}

func uninstallPlugin(c *Context, id plugins.ID, scope plugins.InstallScope, keepData, prune bool) error {
	done := fmt.Sprintf("Uninstalled %s (%s scope)", id, scope)
	if keepData {
		done += ", data preserved"
	}
	if prune {
		done += ", pruned dependencies"
	}
	return claudeDo(c, done, func(cli *plugins.CLI) error { return cli.PluginUninstall(id, scope, keepData, prune) })
}

func togglePlugin(c *Context, id plugins.ID, scope plugins.InstallScope,
	run func(*plugins.Manager, plugins.ID, plugins.InstallScope) error, done string,
) error {
	manager, err := newPluginManager(c)
	if err != nil {
		return err
	}
	if err := run(manager, id, scope); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, done, id)
	return nil
}

func prunePlugins(c *Context, scope plugins.InstallScope, dryRun bool) error {
	cli, err := plugins.NewCLI(c.Log())
	if err != nil {
		return err
	}
	summary, err := cli.PluginPrune(scope, dryRun)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, cmp.Or(summary, "(no output from claude plugin prune)"))
	return nil
}

func validatePlugin(c *Context, args []string) error {
	// claude gets the same lossy text the Rust build passes and prints.
	path := plugins.Lossy(args[0])
	return claudeDo(c, "Validation passed: "+path, func(cli *plugins.CLI) error { return cli.PluginValidate(path) })
}

func addMarketplace(c *Context, source string, scope plugins.InstallScope, sparse []string, archive string) error {
	out, err := apply(c, plugins.Request{Op: plugins.OpAdd, Source: source, Scope: scope, Sparse: sparse, Archive: archive})
	if err != nil {
		return err
	}
	entry := out.Marketplace
	fmt.Fprintf(c.Stdout, "Added marketplace %s (%s)\n", entry.Name, entry.Source)
	return nil
}

func removeMarketplace(c *Context, args []string) error {
	return claudeDo(c, "Removed marketplace "+args[0], func(cli *plugins.CLI) error { return cli.MarketplaceRemove(args[0]) })
}

func updateMarketplaces(c *Context, args []string, archive string) error {
	req := plugins.Request{Op: plugins.OpRefresh, Args: args, Archive: archive}
	done := "Updated all marketplaces"
	if len(args) > 0 {
		req.Target, done = args[0], "Updated marketplace "+args[0]
	}
	if archive != "" && req.Target == "" {
		return errors.New("--archive needs the NAME of the marketplace the ZIP is for")
	}
	if _, err := apply(c, req); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, done)
	return nil
}

func listInstalled(c *Context) error {
	manager, err := plugins.NewManager(c.Log())
	if err != nil {
		return &model.ContextError{
			Context: "Failed to initialize plugin manager. Is Claude Code installed?", Cause: err,
		}
	}
	if c.JSON {
		type row struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Version     string `json:"version"`
			Enabled     bool   `json:"enabled"`
			Source      string `json:"source"`
			InstallPath string `json:"install_path"`
			HasSkills   bool   `json:"has_skills"`
		}
		rows := []row{}
		for _, p := range manager.Plugins {
			rows = append(rows, row{p.ID.String(), p.DisplayName, p.Version, p.Enabled, p.Source.String(), p.InstallPath, p.HasSkills()})
		}
		return output.JSON(c.Stdout, rows)
	}
	if len(manager.Plugins) == 0 {
		fmt.Fprintln(c.Stdout, "No plugins installed.")
		return nil
	}
	fmt.Fprintf(c.Stdout, "%-50s %-12s %-10s Name\n", "ID", "Version", "Status")
	for _, p := range manager.Plugins {
		status := "✗ disabled"
		if p.Enabled {
			status = "✓ enabled"
		}
		fmt.Fprintf(c.Stdout, "%-50s %-12s %-10s %s\n", p.ID, p.Version, status, p.DisplayName)
	}
	return nil
}

func listAvailable(c *Context) error {
	cli, err := plugins.NewCLI(c.Log())
	if err != nil {
		return err
	}
	catalog, err := cli.PluginListAvailable()
	if err != nil {
		return err
	}
	installed := func(id string) bool {
		return slices.ContainsFunc(catalog.Installed, func(p plugins.InstalledPlugin) bool { return p.ID == id })
	}
	if c.JSON {
		type row struct {
			PluginID     string `json:"plugin_id"`
			Name         string `json:"name"`
			Description  string `json:"description"`
			Marketplace  string `json:"marketplace"`
			InstallCount uint64 `json:"install_count"`
			Installed    bool   `json:"installed"`
			Source       string `json:"source"`
		}
		rows := []row{}
		for _, p := range catalog.Available {
			rows = append(rows, row{p.PluginID, p.Name, p.Description, p.Marketplace, p.InstallCount, installed(p.PluginID), p.Source.String()})
		}
		return output.JSON(c.Stdout, rows)
	}
	if len(catalog.Available) == 0 {
		fmt.Fprintln(c.Stdout, "No plugins available in configured marketplaces.")
		return nil
	}
	fmt.Fprintf(c.Stdout, "%-55s %-28s %10s %-10s Description\n", "ID", "Marketplace", "Installs", "Status")
	for _, p := range catalog.Available {
		status := "-"
		if installed(p.PluginID) {
			status = "installed"
		}
		fmt.Fprintf(c.Stdout, "%-55s %-28s %10d %-10s %s\n", plugins.Truncate(p.PluginID, 55),
			plugins.Truncate(p.Marketplace, 28), p.InstallCount, status, plugins.Truncate(p.Description, 60))
	}
	return nil
}

func listMarketplaces(c *Context, _ []string) error {
	cli, err := plugins.NewCLI(c.Log())
	if err != nil {
		return err
	}
	entries, err := cli.MarketplaceList()
	if err != nil {
		return err
	}
	if c.JSON {
		type row struct {
			Name            string `json:"name"`
			Source          string `json:"source"`
			InstallLocation string `json:"install_location"`
		}
		rows := []row{}
		for _, m := range entries {
			rows = append(rows, row{m.Name, m.Source.String(), m.InstallLocation})
		}
		return output.JSON(c.Stdout, rows)
	}
	if len(entries) == 0 {
		fmt.Fprintln(c.Stdout, "No marketplaces configured.")
		return nil
	}
	fmt.Fprintf(c.Stdout, "%-35s %-55s Install location\n", "Name", "Source")
	for _, m := range entries {
		fmt.Fprintf(c.Stdout, "%-35s %-55s %s\n", plugins.Truncate(m.Name, 35),
			plugins.Truncate(m.Source.String(), 55), paths.Native(m.InstallLocation))
	}
	return nil
}
