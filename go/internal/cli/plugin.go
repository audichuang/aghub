package cli

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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

// pluginUsage reports the usage error clap would raise for a plugin command
// line, in clap's words; nil leaves the line to precheck and cobra. clap's
// usage line lists what had been matched when it gave up, and a value or
// positional still "pending" is not yet matched: the order of the checks below
// is what reproduces that.
//
// It returns the line for precheck and cobra to run, rewritten where they would
// read it differently: help ignores an outer level's pending option, pflag
// takes "-a=" for the value "=", and cobra takes the value after "-ga" for a
// subcommand.
func pluginUsage(root *cobra.Command, args []string) ([]string, error) {
	if !slices.Contains(args, "plugin") {
		return args, nil
	}
	p := &usageParse{cmd: root}
	var outer []usageParse
	trailing := false
	level := func(rest ...string) []string { return append(strings.Fields(p.cmd.CommandPath())[1:], rest...) }
	line := []string{}
	for i := 0; i < len(args); i++ {
		tok := args[i]
		line = append(line, tok)
		switch {
		case !trailing && tok == "--":
			trailing = true
		case !trailing && strings.HasPrefix(tok, "--"):
			name, value, inline := strings.Cut(tok[2:], "=")
			if name == "help" {
				if inline {
					return nil, p.unexpectedValue(value, p.helpFlag())
				}
				return level("--help"), p.resolve()
			}
			flag := lookup(p.cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.Lookup(name) })
			if flag == nil {
				return nil, p.unknownLong(name, args[i+1:])
			}
			if flag.Name == "version" && !p.cmd.HasParent() {
				return append(line, args[i+1:]...), p.resolve()
			}
			// Comes before a pending option's missing value.
			if inline && flag.Value.Type() == "bool" {
				return nil, p.unexpectedValue(value, flag)
			}
			if err := p.start(flag); err != nil {
				return nil, err
			}
			if inline {
				if err := p.match(flag, value); err != nil {
					return nil, err
				}
			} else if flag.Value.Type() != "bool" {
				p.opt = flag
			}
		case !trailing && len(tok) > 1 && tok[0] == '-':
			for j := 1; j < len(tok); j++ {
				if tok[j] == 'h' {
					return level("-h"), p.resolve()
				}
				flag := lookup(p.cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.ShorthandLookup(tok[j : j+1]) })
				if flag == nil {
					return nil, p.unexpected("-"+string([]rune(tok[j:])[0]), true)
				}
				if flag.Name == "version" && !p.cmd.HasParent() {
					return append(line, args[i+1:]...), p.resolve()
				}
				if err := p.start(flag); err != nil {
					return nil, err
				}
				if flag.Value.Type() == "bool" {
					continue
				}
				if j > 1 {
					line = append(line[:len(line)-1], tok[:j], "-"+tok[j:])
				}
				if rest := tok[j+1:]; rest != "" {
					if rest == "=" {
						line[len(line)-1] = "--" + flag.Name + "="
					}
					if err := p.match(flag, strings.TrimPrefix(rest, "=")); err != nil {
						return nil, err
					}
				} else {
					p.opt = flag
				}
				break
			}
		case !trailing && p.opt != nil && (len(p.values) == 0 || p.opt.Annotations[greedyValues] != nil):
			p.values = append(p.values, tok)
		case p.cmd.HasSubCommands():
			sub := subcommand(p.cmd, tok)
			switch {
			case sub == nil:
				return nil, p.unrecognized(tok, similar(tok, subcommandNames(p.cmd)))
			case trailing:
				return nil, fmt.Errorf("unexpected argument '%s' found\n\n  tip: subcommand '%[1]s' exists; to use it, "+
					"remove the '--' before it\n\nUsage: %s", tok, p.fullUsage())
			case sub.Name() == "help":
				line = level(args[i:]...)
				for _, name := range args[i+1:] {
					if sub = subcommand(p.cmd, name); sub == nil {
						return nil, p.unrecognized(name, nil)
					}
					p.cmd = sub
				}
				return line, nil
			}
			if !p.cmd.HasParent() && sub.Name() != "plugin" {
				return append(line, args[i+1:]...), nil
			}
			// clap matches an option still pending here only after the
			// subcommand's line parsed, so that line's error wins.
			if p.opt != nil {
				outer = append(outer, *p)
			}
			*p = usageParse{cmd: sub}
		default:
			// The arity is checked before the pending value is.
			taken := p.words
			if p.word != nil {
				taken++
			}
			if taken >= len(p.positionals()) {
				return nil, p.unexpected(tok, false)
			}
			if err := p.resolve(); err != nil {
				return nil, err
			}
			p.word = &tok
		}
	}
	if err := p.resolve(); err != nil {
		return nil, err
	}
	if p.cmd.HasSubCommands() {
		// With nothing at all on its level a group prints its help instead.
		if !p.cmd.HasParent() {
			return line, nil
		}
		if len(p.used) == 0 {
			return level(), nil
		}
		names := strings.Join(subcommandNames(p.cmd), ", ")
		return nil, fmt.Errorf("'%s' requires a subcommand but one was not provided\n  [subcommands: %s]\n\nUsage: %s",
			p.cmd.CommandPath(), names, p.fullUsage())
	}
	for _, name := range p.positionals()[p.words:] {
		if strings.HasPrefix(name, "<") {
			return nil, fmt.Errorf("the following required arguments were not provided:\n  %s\n\nUsage: %s",
				name, p.smartUsage(p.used))
		}
	}
	for _, level := range slices.Backward(outer) {
		if err := level.resolve(); err != nil {
			return nil, err
		}
	}
	return line, nil
}

// usageParse is one command level of the walk above.
type usageParse struct {
	cmd    *cobra.Command
	used   []*pflag.Flag // matched flags, in order
	words  int           // matched positionals
	opt    *pflag.Flag   // option whose values are pending
	values []string
	word   *string // pending positional
}

func (p *usageParse) positionals() []string { return strings.Fields(p.cmd.Use)[1:] }

func (p *usageParse) global(f *pflag.Flag) bool {
	return p.cmd.Root().PersistentFlags().Lookup(f.Name) != nil
}

// helpFlag stands in for --help, which cobra only adds once it executes.
func (p *usageParse) helpFlag() *pflag.Flag { return &pflag.Flag{Name: "help", Value: boolValue{}} }

type boolValue struct{ pflag.Value }

func (boolValue) Type() string { return "bool" }

// resolve matches whatever is pending, validating its values.
func (p *usageParse) resolve() error {
	if err := p.awaitingValue(); err != nil {
		return err
	}
	if p.opt != nil {
		if err := p.match(p.opt, p.values...); err != nil {
			return err
		}
		p.opt, p.values = nil, nil
	}
	if p.word != nil {
		if p.positionals()[p.words] == "<PATH>" && *p.word == "" {
			return errors.New("a value is required for '<PATH>' but none was supplied")
		}
		p.words, p.word = p.words+1, nil
	}
	return nil
}

func (p *usageParse) awaitingValue() error {
	if p.opt == nil || len(p.values) > 0 {
		return nil
	}
	return fmt.Errorf("a value is required for '%s' but none was supplied%s", flagSpelling(p.opt), possibleValues(p.opt))
}

// start resolves what came before a known flag, and matches the flag at once
// when it takes no value.
func (p *usageParse) start(flag *pflag.Flag) error {
	if err := p.resolve(); err != nil {
		return err
	}
	if flag.Value.Type() == "bool" {
		return p.match(flag)
	}
	return nil
}

// match records a complete occurrence of flag. A repeat is refused before its
// values are looked at.
func (p *usageParse) match(flag *pflag.Flag, values ...string) error {
	repeated := slices.Contains(p.used, flag)
	if repeated && !strings.HasSuffix(flag.Value.Type(), "Array") {
		return fmt.Errorf("the argument '%s' cannot be used multiple times\n\nUsage: %s", flagSpelling(flag), p.fullUsage())
	}
	for _, value := range values {
		if err := checkValue(flag, value); err != nil {
			return err
		}
	}
	if !repeated {
		p.used = append(p.used, flag)
	}
	return nil
}

func flagSpelling(f *pflag.Flag) string {
	if f.Value.Type() == "bool" {
		return "--" + f.Name
	}
	placeholder := "<" + strings.ToUpper(f.Name) + ">"
	if v := f.Annotations[valueName]; v != nil {
		placeholder = v[0]
	}
	return "--" + f.Name + " " + placeholder
}

func possibleValues(f *pflag.Flag) string {
	if v := f.Annotations[possible]; v != nil {
		return "\n  [possible values: " + strings.Join(v, ", ") + "]"
	}
	return ""
}

func checkValue(f *pflag.Flag, value string) error {
	values := f.Annotations[possible]
	if values == nil || slices.Contains(values, value) {
		return nil
	}
	if value == "" {
		return fmt.Errorf("a value is required for '%s' but none was supplied%s", flagSpelling(f), possibleValues(f))
	}
	tip := ""
	if close := similar(value, values); close != nil {
		tip = fmt.Sprintf("\n\n  tip: a similar value exists: '%s'", close[len(close)-1])
	}
	return fmt.Errorf("invalid value '%s' for '%s'%s%s", value, flagSpelling(f), possibleValues(f), tip)
}

func (p *usageParse) fullUsage() string {
	parts := []string{p.cmd.CommandPath()}
	if p.cmd.Name() != "help" {
		parts = append(parts, "[OPTIONS]")
	}
	parts = append(parts, p.positionals()...)
	if p.cmd.HasSubCommands() {
		parts = append(parts, "<COMMAND>")
	}
	return strings.Join(parts, " ")
}

// smartUsage is clap's usage line naming the flags in use.
func (p *usageParse) smartUsage(used []*pflag.Flag) string {
	parts := []string{p.cmd.CommandPath()}
	for _, f := range used {
		parts = append(parts, flagSpelling(f))
	}
	for i, name := range p.positionals() {
		if i < p.words || i == p.words && p.word != nil {
			name = "<" + strings.Trim(name, "<>[]") + ">"
		}
		parts = append(parts, name)
	}
	if p.cmd.HasSubCommands() {
		parts = append(parts, "<COMMAND>")
	}
	return strings.Join(parts, " ")
}

// own reports a flag declared on the current command rather than inherited.
func (p *usageParse) own(f *pflag.Flag) bool {
	return f.Name != "help" && f.Name != "version" && p.global(f) != p.cmd.HasParent()
}

// ownFlags are in declaration order, which is how clap lists and ranks them.
func ownFlags(cmd *cobra.Command) *pflag.FlagSet {
	set := cmd.Flags()
	if !cmd.HasParent() {
		set = cmd.PersistentFlags()
	}
	set.SortFlags = false
	return set
}

// unexpectedValue is "=value" on a flag that takes none. Once one of the
// command's own arguments was matched, clap shows them all as one group.
func (p *usageParse) unexpectedValue(value string, flag *pflag.Flag) error {
	p.word = nil // a pending positional is not listed here
	used := slices.Clone(p.used)
	if !slices.ContainsFunc(used, func(f *pflag.Flag) bool { return f.Name == flag.Name }) {
		used = append(used, flag)
	}
	usage := p.smartUsage(used)
	if p.words > 0 || slices.ContainsFunc(p.used, p.own) {
		parts := []string{p.cmd.CommandPath()}
		for _, f := range used {
			if !p.own(f) {
				parts = append(parts, flagSpelling(f))
			}
		}
		var members []string
		for _, name := range p.positionals() {
			members = append(members, strings.Trim(name, "<>[]"))
		}
		ownFlags(p.cmd).VisitAll(func(f *pflag.Flag) {
			if p.own(f) {
				members = append(members, flagSpelling(f))
			}
		})
		parts = append(parts, "<"+strings.Join(members, "|")+">")
		if p.cmd.HasSubCommands() {
			parts = append(parts, "<COMMAND>")
		}
		usage = strings.Join(parts, " ")
	}
	return fmt.Errorf("unexpected value '%s' for '--%s' found; no more were expected\n\nUsage: %s", value, flag.Name, usage)
}

// unexpected is an argument nothing takes: clap's usage for it is the full one.
func (p *usageParse) unexpected(arg string, isFlag bool) error {
	tip := ""
	if isFlag && !p.cmd.HasSubCommands() && len(p.positionals()) > 0 {
		tip = fmt.Sprintf("\n\n  tip: to pass '%s' as a value, use '-- %[1]s'", arg)
	}
	return fmt.Errorf("unexpected argument '%s' found%s\n\nUsage: %s", arg, tip, p.fullUsage())
}

// longNames are the candidates for a mistyped flag, own ones before inherited.
func longNames(cmd *cobra.Command) []string {
	var names []string
	add := func(f *pflag.Flag) {
		if f.Name != "help" && f.Name != "version" && !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
	}
	globals := cmd.Root().PersistentFlags()
	globals.SortFlags = false
	ownFlags(cmd).VisitAll(add)
	globals.VisitAll(add)
	names = append(names, "help")
	if !cmd.HasParent() {
		names = append(names, "version")
	}
	return names
}

func (p *usageParse) unknownLong(name string, rest []string) error {
	used := slices.Clone(p.used)
	if p.opt != nil && len(p.values) > 0 {
		// clap drops a flag from the line when its repeat is still pending.
		if i := slices.Index(used, p.opt); i >= 0 {
			used = slices.Delete(used, i, i+1)
		} else {
			used = append(used, p.opt)
		}
	}
	arg, tip := "--"+name, ""
	if close := similar(name, longNames(p.cmd)); close != nil {
		best := close[len(close)-1]
		tip = fmt.Sprintf("\n\n  tip: a similar argument exists: '--%s'", best)
		flag := lookup(p.cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.Lookup(best) })
		if best == "help" {
			flag = p.helpFlag()
		}
		if flag != nil && !slices.Contains(used, flag) {
			used = append(used, flag)
		}
	} else {
		for _, word := range rest {
			if sub := subcommand(p.cmd, word); sub != nil {
				if close := similar(name, longNames(sub)); close != nil {
					tip = fmt.Sprintf("\n\n  tip: '%s --%s' exists", word, close[len(close)-1])
					break
				}
			}
		}
		if tip == "" && !p.cmd.HasSubCommands() && len(p.positionals()) > 0 {
			tip = fmt.Sprintf("\n\n  tip: to pass '%s' as a value, use '-- %[1]s'", arg)
		}
	}
	usage := p.fullUsage()
	if len(used) > 0 || p.words > 0 || p.word != nil {
		usage = p.smartUsage(used)
	}
	return fmt.Errorf("unexpected argument '%s' found%s\n\nUsage: %s", arg, tip, usage)
}

func (p *usageParse) unrecognized(name string, close []string) error {
	tip := ""
	switch quoted := "'" + strings.Join(close, "', '") + "'"; {
	case len(close) == 1:
		tip = "\n\n  tip: a similar subcommand exists: " + quoted
	case len(close) > 1:
		tip = "\n\n  tip: some similar subcommands exist: " + quoted
	}
	return fmt.Errorf("unrecognized subcommand '%s'%s\n\nUsage: %s", name, tip, p.fullUsage())
}

func subcommandNames(cmd *cobra.Command) []string {
	var names []string
	for _, sub := range cmd.Commands() {
		names = append(names, sub.Name())
	}
	return names
}

// similar is clap's "did you mean": candidates above 0.7 Jaro similarity, the
// closest last.
func similar(word string, candidates []string) []string {
	var close []string
	for _, c := range candidates {
		if jaro(word, c) > 0.7 {
			close = append(close, c)
		}
	}
	slices.SortStableFunc(close, func(a, b string) int { return cmp.Compare(jaro(word, a), jaro(word, b)) })
	return close
}

func jaro(a, b string) float64 {
	x, y := []rune(a), []rune(b)
	window := max(max(len(x), len(y))/2-1, 0)
	taken := make([]bool, len(y))
	var matched []rune
	for i, r := range x {
		for j := max(0, i-window); j < min(len(y), i+window+1); j++ {
			if !taken[j] && y[j] == r {
				taken[j] = true
				matched = append(matched, r)
				break
			}
		}
	}
	if len(matched) == 0 {
		return 0
	}
	k, swapped := 0, 0
	for j, ok := range taken {
		if ok {
			if y[j] != matched[k] {
				swapped++
			}
			k++
		}
	}
	m := float64(len(matched))
	return (m/float64(len(x)) + m/float64(len(y)) + (m-float64(swapped/2))/m) / 3
}
