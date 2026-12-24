package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/plugins"
)

func (a *app) pluginCmd() *cobra.Command {
	leaf := func(use, short string, args cobra.PositionalArgs) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: args, RunE: a.run(pluginMutation)}
	}
	// byID is a mutation that takes a PLUGIN_ID.
	byID := func(use, short string) *cobra.Command {
		cmd := leaf(use, short, cobra.ExactArgs(1))
		cmd.RunE = a.run(pluginIDMutation)
		return cmd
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
	available := list.Flags().Bool("available", false, "Include plugins available in configured marketplaces")
	list.RunE = a.run(func(c *Context, _ []string) error {
		if *available {
			return listAvailable(c)
		}
		return listInstalled(c)
	})
	marketplaces := leaf("list", "List configured marketplaces", cobra.NoArgs)
	marketplaces.RunE = a.run(listMarketplaces)
	uninstall := scoped(byID("uninstall <PLUGIN_ID>", "Uninstall a plugin"), "global")
	uninstall.Flags().Bool("keep-data", false, "Preserve the plugin's persistent data directory")
	uninstall.Flags().Bool("prune", false, "Also remove auto-installed dependencies that are no longer needed")
	prune := scoped(leaf("prune", "Remove auto-installed dependencies that are no longer needed", cobra.NoArgs), "global")
	prune.Flags().Bool("dry-run", false, "List what would be removed without removing")

	add := scoped(leaf("add <SOURCE>", "Add a marketplace (owner/repo, git URL, local path, or marketplace.json URL)", cobra.ExactArgs(1)), "global")
	add.Flags().StringArray("sparse", nil, "Limit checkout to specific directories via git sparse-checkout (for monorepos). Example: --sparse .claude-plugin plugins")
	valued(add, "sparse", "<PATHS>...")
	greedy(add, "sparse")
	marketplace := a.group(&cobra.Command{Use: "marketplace", Short: "Manage plugin marketplaces"},
		marketplaces,
		add,
		leaf("remove <NAME>", "Remove a marketplace by name", cobra.ExactArgs(1)),
		leaf("update [NAME]", "Refresh marketplaces (no name = refresh all)", cobra.MaximumNArgs(1)),
	)

	return a.group(&cobra.Command{Use: "plugin", Short: "Manage Claude Code plugins"},
		list,
		scoped(byID("install <PLUGIN_ID>", `Install a plugin (e.g. "frontend-design@claude-plugins-official")`), "global"),
		uninstall,
		scoped(byID("update <PLUGIN_ID>", "Update a plugin to its latest version (restart required to apply)"), "global"),
		scoped(byID("enable <PLUGIN_ID>", "Enable a plugin (optionally in a specific scope)"), ""),
		scoped(byID("disable <PLUGIN_ID>", "Disable a plugin (optionally in a specific scope)"), ""),
		prune,
		leaf("validate <PATH>", "Validate a plugin or marketplace manifest at the given path", pathArg),
		marketplace,
	)
}

// `--json` reaches every plugin action but only the two listings have a JSON
// form; refusing beats prose on a zero exit.
var errPluginJSON = errors.New("--json is supported only by `plugin list` and `plugin " +
	"marketplace list`; this action prints a human-readable result")

func pluginMutation(c *Context, args []string) error {
	if c.JSON {
		return errPluginJSON
	}
	return stub(c, args)
}

func pluginIDMutation(c *Context, args []string) error {
	if c.JSON {
		return errPluginJSON
	}
	if _, err := plugins.ParseID(args[0]); err != nil {
		return pluginFailure(c, &plugins.ContextError{Context: "Invalid plugin ID: " + args[0], Cause: err})
	}
	return stub(c, args)
}

// pluginFailure prints a chain of causes as anyhow does: ": "-joined in the
// JSON envelope, under "Caused by:" on stderr.
func pluginFailure(c *Context, err error) error {
	var chain []string
	for link := err; ; {
		ctx, ok := link.(*plugins.ContextError)
		if !ok {
			chain = append(chain, link.Error())
			break
		}
		chain = append(chain, ctx.Context)
		link = ctx.Cause
	}
	if len(chain) == 1 {
		return err
	}
	if c.JSON {
		type body struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
		}
		envelope := struct {
			Error body `json:"error"`
		}{body{Code: model.CodeCLI, Message: strings.Join(chain, ": ")}}
		if writeErr := output.JSON(c.Stdout, envelope); writeErr != nil {
			return writeErr
		}
		c.NoteAnswerOnStdout()
	}
	text := chain[0] + "\n\nCaused by:"
	for i, cause := range chain[1:] {
		first, rest := "    ", "    "
		if len(chain) > 2 {
			first, rest = fmt.Sprintf("%5d: ", i), "       "
		}
		text += "\n" + first + strings.ReplaceAll(cause, "\n", "\n"+rest)
	}
	return errors.New(text)
}

func pluginLog(c *Context) plugins.Log { return plugins.Log{W: c.Stderr, Verbose: c.Verbose} }

func listInstalled(c *Context) error {
	manager, err := plugins.NewManager(pluginLog(c))
	if err != nil {
		return pluginFailure(c, &plugins.ContextError{
			Context: "Failed to initialize plugin manager. Is Claude Code installed?", Cause: err,
		})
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
	cli, err := plugins.NewCLI(pluginLog(c))
	if err != nil {
		return err
	}
	catalog, err := cli.PluginListAvailable()
	if err != nil {
		return pluginFailure(c, err)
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
	cli, err := plugins.NewCLI(pluginLog(c))
	if err != nil {
		return err
	}
	entries, err := cli.MarketplaceList()
	if err != nil {
		return pluginFailure(c, err)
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
			plugins.Truncate(m.Source.String(), 55), m.InstallLocation)
	}
	return nil
}
