package cli

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Help is printed in clap's layout, because scripts and agents read it like any
// other stdout. A command's Short is its summary and Long the paragraphs after
// it; a flag's usage holds both, separated by a blank line. -h prints the
// summary only, --help and the help subcommand print everything.

//go:embed help_scope.txt
var scopeHelp string

// Annotation keys of flags; a command's Annotations are keyed by placeholder.
const (
	valueName    = "value"
	possible     = "possible"
	visibleAlias = "alias"
)

// valued sets a flag's placeholder (default: <FLAG_NAME>) and its closed set of
// values, if it has one.
func valued(cmd *cobra.Command, name, placeholder string, values ...string) {
	annotate(cmd, name, valueName, placeholder)
	if len(values) > 0 {
		annotate(cmd, name, possible, values...)
	}
}

func annotate(cmd *cobra.Command, name, key string, values ...string) {
	if err := cmd.Flags().SetAnnotation(name, key, values); err != nil {
		panic(err) // a flag name typo
	}
}

// argHelp describes a positional argument, named as it is written in Use.
func argHelp(cmd *cobra.Command, placeholder, text string, values ...string) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[placeholder] = text
	if len(values) > 0 {
		cmd.Annotations[placeholder+possible] = strings.Join(values, ", ")
	}
	return cmd
}

// helpItem is one row of the Arguments or Options section.
type helpItem struct {
	order int
	key   string
	short string // "-a, " or ""
	name  string // "--agent <AGENT>"
	text  string
	specs []string // "[default: x]"
}

func helpText(cmd *cobra.Command, long bool) string {
	isHelp := cmd.Name() == "help"
	long = long && !isHelp // nothing in it has a longer text
	about := cmd.Short
	if cmd.Long != "" {
		about += ".\n\n" + cmd.Long
	}
	var options []helpItem
	if !isHelp {
		options = optionItems(cmd, long)
	}
	var sections []string

	var args []helpItem
	for _, name := range argNames(cmd) {
		item := helpItem{name: name, text: cmd.Annotations[name]}
		if values := cmd.Annotations[name+possible]; values != "" {
			item.specs = []string{"[possible values: " + values + "]"}
		}
		args = append(args, item)
	}
	if len(args) > 0 {
		sections = append(sections, "Arguments:\n"+renderItems(args, long))
	}
	if cmd.HasSubCommands() {
		sections = append(sections, "Commands:\n"+renderCommands(cmd.Commands()))
	}
	if len(options) > 0 {
		sections = append(sections, "Options:\n"+renderItems(options, long))
	}
	if !cmd.HasParent() {
		sections = append(sections, strings.TrimSuffix(scopeHelp, "\n"))
	}
	if long && cmd.Example != "" {
		sections = append(sections, "Examples:\n"+cmd.Example)
	}
	return summary(about, long) + "\n\n" + usageLine(cmd, nil) + "\n\n" + strings.Join(sections, "\n\n") + "\n"
}

// usageLine is the "Usage:" line. An error shows the arguments that were used, by
// flag name or placeholder, where help shows [OPTIONS].
func usageLine(cmd *cobra.Command, used []string) string {
	line := []string{"Usage:", programPath(cmd)}
	if len(used) == 0 && cmd.Name() != "help" {
		line = append(line, "[OPTIONS]")
	}
	l, args := level{cmd: cmd}, argNames(cmd)
	flags := requiredFlags(cmd)
	for _, name := range used {
		if i := slices.Index(args, name); i >= 0 {
			args[i] = asRequired(name)
		} else if !slices.Contains(flags, name) {
			flags = append(flags, name)
		}
	}
	for _, name := range flags {
		line = append(line, l.shown(name))
	}
	line = append(line, args...)
	if cmd.HasSubCommands() {
		line = append(line, "<COMMAND>")
	}
	return strings.Join(line, " ")
}

func programPath(cmd *cobra.Command) string {
	return Program + strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name())
}

// argNames lists the placeholders of cmd's positional arguments.
func argNames(cmd *cobra.Command) []string { return strings.Fields(cmd.Use)[1:] }

func asRequired(placeholder string) string { return "<" + strings.Trim(placeholder, "<[]>") + ">" }

func requiredFlags(cmd *cobra.Command) (names []string) {
	cmd.Flags().SortFlags = false
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Annotations[cobra.BashCompOneRequiredFlag] != nil {
			names = append(names, f.Name)
		}
	})
	return names
}

// flagName is a flag as help and errors spell it: "--agent <AGENT>".
func flagName(f *pflag.Flag) string {
	name := "--" + f.Name
	if f.Value.Type() == "bool" {
		return name
	}
	if v := f.Annotations[valueName]; v != nil {
		return name + " " + v[0]
	}
	return name + " <" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_")) + ">"
}

func summary(text string, long bool) string {
	first, _, more := strings.Cut(text, "\n\n")
	if more && !long {
		return strings.TrimSuffix(first, ".")
	}
	return text
}

func renderCommands(cmds []*cobra.Command) string {
	width := 0
	for _, c := range cmds {
		width = max(width, len(c.Name()))
	}
	lines := make([]string, len(cmds))
	for i, c := range cmds {
		lines[i] = fmt.Sprintf("  %-*s  %s", width, c.Name(), c.Short)
		if alias := c.Annotations[visibleAlias]; alias != "" {
			lines[i] += " [alias: " + alias + "]"
		}
	}
	return strings.Join(lines, "\n")
}

// optionItems lists the visible flags in clap's order: by position within the
// level that declares them, own flags and globals interleaved, ties by letter.
func optionItems(cmd *cobra.Command, long bool) (items []helpItem) {
	add := func(order int, f *pflag.Flag) {
		if f.Hidden {
			return
		}
		item := helpItem{order: order, key: f.Name, name: flagName(f), text: summary(f.Usage, long)}
		if f.Shorthand != "" {
			item.short = "-" + f.Shorthand + ", "
			item.key = strings.ToLower(f.Shorthand)
		}
		if f.Value.Type() == "string" && f.DefValue != "" {
			item.specs = append(item.specs, "[default: "+f.DefValue+"]")
		}
		if v := f.Annotations[visibleAlias]; v != nil {
			item.specs = append(item.specs, "[alias: --"+v[0]+"]")
		}
		if v := f.Annotations[possible]; v != nil {
			item.specs = append(item.specs, "[possible values: "+strings.Join(v, ", ")+"]")
		}
		items = append(items, item)
	}

	const last = 999
	globals, own := cmd.Root().PersistentFlags(), cmd.Flags()
	globals.SortFlags, own.SortFlags = false, false
	order := 0
	globals.VisitAll(func(f *pflag.Flag) { add(order, f); order++ })
	order = 0
	own.VisitAll(func(f *pflag.Flag) {
		switch {
		case f.Name == "help" || globals.Lookup(f.Name) != nil:
		case f.Name == "version" && !cmd.HasParent():
			add(last, f)
		default:
			add(order, f)
			order++
		}
	})
	helpUsage := "Print help (see more with '--help')"
	if long {
		helpUsage = "Print help (see a summary with '-h')"
	}
	items = append(items, helpItem{order: last, key: "h", short: "-h, ", name: "--help", text: helpUsage})
	slices.SortStableFunc(items, func(a, b helpItem) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.key, b.key))
	})
	for i := range items { // options without a letter line up with the others
		if items[i].short == "" {
			items[i].short = "    "
		}
	}
	return items
}

func renderItems(items []helpItem, long bool) string {
	sep := " "
	if long {
		sep = "\n"
	}
	texts := make([]string, len(items))
	width, name := 0, 0
	for i, item := range items {
		width = max(width, len(item.short+item.name))
		name = max(name, len(item.name))
		texts[i] = strings.Join(item.specs, sep)
		if item.text != "" && texts[i] != "" && long {
			texts[i] = "\n\n" + texts[i]
		} else if item.text != "" && texts[i] != "" {
			texts[i] = " " + texts[i]
		}
		texts[i] = item.text + texts[i]
	}
	// clap's rule for putting every text on its own line: the names take over
	// 40 of 100 columns and some text does not fit in the rest.
	taken := name + 12
	below := long || taken > 40 && slices.ContainsFunc(texts, func(s string) bool { return len([]rune(s)) > 100-taken })

	rows := make([]string, len(items))
	for i, item := range items {
		if below {
			rows[i] = "  " + item.short + item.name + "\n          " + strings.ReplaceAll(texts[i], "\n", "\n          ")
		} else {
			rows[i] = fmt.Sprintf("  %-*s  %s", width, item.short+item.name, texts[i])
		}
	}
	if long {
		return strings.Join(rows, "\n\n")
	}
	return strings.Join(rows, "\n")
}
