package cli

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Annotation keys of flags that only the parser below reads.
const (
	// greedyValues marks a flag that takes every following word (clap's
	// num_args = 1..), unless its value was attached with "=".
	greedyValues = "greedy"
	otherNames   = "other-names"
	// conflicts names the one flag this one excludes. On a command, the key
	// placeholder+conflicts does the same for an argument that may be left out
	// only when that flag is given.
	conflicts = "conflicts"
)

func greedy(cmd *cobra.Command, name string) {
	annotate(cmd, name, greedyValues)
}

// usageError is clap's text for arguments it rejects, without "error: ".
type usageError string

func (e usageError) Error() string { return string(e) }

// level is one command on the line: "source" and "sync" are parsed apart, and
// clap checks the values of the outer one last.
type level struct {
	cmd     *cobra.Command
	out     *[]string // the line for cobra
	given   []string  // flag names and argument placeholders, in order
	pending *pending
	words   int // positional arguments so far
}

// pending is an argument whose values are not checked until the next one starts,
// so an unknown flag is reported before a bad value in front of it.
type pending struct {
	flag   *pflag.Flag // nil for a positional argument
	name   string
	values []string
}

// precheck parses the arguments as clap does, because its errors, their order
// and its precedence of --help and --version differ from cobra's. What it
// accepts is handed to cobra respelled, one "--flag=value" per value, because
// pflag reads "-a=" as the value "=" and cobra the word after "-ga" as a
// subcommand.
func (a *app) precheck(root *cobra.Command, args []string) (out []string, version bool, err error) {
	out = []string{} // never nil: cobra would read os.Args
	l := &level{cmd: root, out: &out}
	outer := []*level{}
	escaped := false       // after "--"
	var opened *pflag.Flag // the flag that still takes the next word
	for i, tok := range args {
		if !escaped {
			if sub := subcommand(l.cmd, tok); sub != nil && opened == nil {
				if sub.Name() == "help" {
					cmd := l.cmd
					for _, name := range args[i+1:] {
						if sub = subcommand(cmd, name); sub == nil {
							if cmd.Name() == "help" { // has no --help to point to
								return out, false, usageError(fmt.Sprintf("unrecognized subcommand '%s'\n\n%s", echo(cmd, name), usageLine(cmd, nil)))
							}
							return out, false, fail(fmt.Sprintf("unrecognized subcommand '%s'", echo(cmd, name)), usageLine(cmd, nil))
						}
						cmd = sub
					}
					a.longHelp = true
					return append(append(out, args[i+1:]...), "--help"), false, nil
				}
				outer = append(outer, l)
				l = &level{cmd: sub, out: &out}
				out = append(out, tok)
				continue
			}
			if tok == "--" {
				escaped = true
				out = append(out, tok)
				continue
			}
			if len(tok) > 1 && tok[0] == '-' {
				var done string
				if strings.HasPrefix(tok, "--") {
					opened, done, err = l.long(tok[2:], args[i+1:])
				} else {
					opened, done, err = l.short(tok[1:])
				}
				if err != nil {
					return out, false, err
				}
				switch done {
				case "help":
					a.longHelp = tok[1] == '-'
					return append(out, "--help"), false, nil
				case "version":
					return out, true, nil
				}
				continue
			}
			if opened != nil {
				if l.pending.values == nil {
					out = out[:len(out)-1]
				}
				out = append(out, "--"+opened.Name+"="+tok)
				l.pending.values = append(l.pending.values, tok)
				if _, more := opened.Annotations[greedyValues]; !more {
					opened = nil
				}
				continue
			}
		}
		if err := l.word(tok, escaped); err != nil {
			return out, false, err
		}
		out = append(out, tok)
	}
	if err := l.finish(); err != nil {
		return out, false, err
	}
	if l.cmd.HasSubCommands() {
		return out, false, nil // clap prints the help before it checks the outer levels
	}
	for _, l := range slices.Backward(outer) {
		if err := l.resolve(); err != nil {
			return out, false, err
		}
	}
	return out, false, nil
}

// long parses what follows "--". It returns the flag if it takes the next word,
// or the name of a built-in that ends the parse.
func (l *level) long(arg string, rest []string) (opened *pflag.Flag, done string, err error) {
	name, value, inline := strings.Cut(arg, "=")
	flag := l.lookup(func(f *pflag.FlagSet) *pflag.Flag { return f.Lookup(name) })
	if flag == nil && name != "help" {
		return nil, "", l.unknownLong(name, rest)
	}
	if flag != nil && flag.Value.Type() != "bool" {
		return l.option(flag, value, inline)
	}
	if flag != nil {
		name = flag.Name
	}
	if inline {
		return nil, "", fail(fmt.Sprintf("unexpected value '%s' for '--%s' found; no more were expected", value, name),
			l.unwantedValueUsage(name))
	}
	return l.boolean(name)
}

func (l *level) short(letters string) (opened *pflag.Flag, done string, err error) {
	for letters != "" {
		letter, size := utf8.DecodeRuneInString(letters)
		rest := letters[size:]
		unknown := "-" + letters[:size]
		if letter == utf8.RuneError && size == 1 {
			unknown = "-" + letters // not UTF-8: clap gives up on the rest
		}
		letters = rest
		if letter == 'h' {
			return l.boolean("help")
		}
		var flag *pflag.Flag
		if letter < utf8.RuneSelf {
			flag = l.lookup(func(f *pflag.FlagSet) *pflag.Flag { return f.ShorthandLookup(string(letter)) })
		}
		if flag == nil {
			_ = l.resolve()
			unknown = echo(l.cmd, unknown)
			return nil, "", fail(fmt.Sprintf("unexpected argument '%s' found", unknown),
				usageLine(l.cmd, nil), l.asValue(unknown)...)
		}
		if flag.Value.Type() != "bool" {
			value, inline := strings.CutPrefix(rest, "=")
			return l.option(flag, value, inline || rest != "")
		}
		if _, done, err = l.boolean(flag.Name); err != nil || done != "" {
			return nil, done, err
		}
	}
	return nil, "", nil
}

func (l *level) boolean(name string) (*pflag.Flag, string, error) {
	if err := l.resolve(); err != nil {
		return nil, "", err
	}
	if name == "help" || name == "version" && !l.cmd.HasParent() {
		return nil, name, nil
	}
	*l.out = append(*l.out, "--"+name)
	return nil, "", l.give(name)
}

func (l *level) option(flag *pflag.Flag, value string, inline bool) (*pflag.Flag, string, error) {
	if err := l.resolve(); err != nil {
		return nil, "", err
	}
	l.pending = &pending{flag: flag, name: flag.Name}
	if !inline {
		*l.out = append(*l.out, "--"+flag.Name)
		return flag, "", nil
	}
	*l.out = append(*l.out, "--"+flag.Name+"="+value)
	l.pending.values = []string{value}
	return nil, "", l.resolve()
}

func (l *level) word(tok string, escaped bool) error {
	names := argNames(l.cmd)
	if l.words < len(names) {
		if err := l.resolve(); err != nil {
			return err
		}
		l.pending = &pending{name: names[l.words], values: []string{tok}}
		l.words++
		return nil
	}
	_ = l.resolve()
	usage := usageLine(l.cmd, nil)
	shown := tok
	if subcommand(l.cmd, tok) == nil { // "-- list" names a known word
		shown = echo(l.cmd, tok)
	}
	unexpected := fmt.Sprintf("unexpected argument '%s' found", shown)
	if !l.cmd.HasSubCommands() {
		return fail(unexpected, usage)
	}
	if escaped && subcommand(l.cmd, tok) != nil {
		return fail(unexpected, usage, fmt.Sprintf("subcommand '%s' exists; to use it, remove the '--' before it", tok))
	}
	var subs, tips []string
	for _, sub := range l.cmd.Commands() {
		subs = append(append(subs, sub.Name()), sub.Aliases...)
	}
	if near := similar(tok, subs); len(near) == 1 {
		tips = []string{fmt.Sprintf("a similar subcommand exists: '%s'", near[0])}
	} else if len(near) > 1 {
		tips = []string{fmt.Sprintf("some similar subcommands exist: '%s'", strings.Join(near, "', '"))}
	}
	return fail(fmt.Sprintf("unrecognized subcommand '%s'", shown), usage, tips...)
}

// resolve checks the values of the argument parsed before.
func (l *level) resolve() error {
	p := l.pending
	if p == nil {
		return nil
	}
	l.pending = nil
	shown, check := p.name, checkWord(p.name)
	var choices []string
	if p.flag != nil {
		shown, choices, check = flagName(p.flag), p.flag.Annotations[possible], nil
		if v, ok := p.flag.Value.(checker); ok {
			check = v.checkValue
		}
	} else if list := l.cmd.Annotations[p.name+possible]; list != "" {
		choices = strings.Split(list, ", ")
	}
	if len(p.values) == 0 && strings.HasSuffix(shown, "]") { // an optional value
		p.values = []string{""}
	}
	if len(p.values) == 0 {
		return invalidValue("", shown, choices)
	}
	if err := l.give(p.name); err != nil {
		return err
	}
	// Only a path may hold bytes that are not UTF-8, and only a path is refused as errNoValue.
	path := false
	if check != nil {
		_, err := check("")
		path = errors.Is(err, errNoValue)
	}
	for _, value := range p.values {
		if !utf8.ValidString(value) && !path && choices == nil {
			return fail("invalid UTF-8 was detected in one or more arguments", usageLine(l.cmd, nil))
		}
		if p.flag == nil && choices != nil {
			if !slices.ContainsFunc(choices, func(name string) bool { return sameResource(name, value) }) {
				return invalidValue(value, shown, choices)
			}
			continue
		}
		if check == nil {
			continue
		}
		bad, err := check(value)
		switch {
		case err == nil:
		case errors.Is(err, errNoValue) || choices != nil:
			return invalidValue(bad, shown, choices)
		default:
			return fail(fmt.Sprintf("invalid value '%s' for '%s': %v", bad, shown, err), "")
		}
	}
	return nil
}

// checkWord is the check of a positional argument other than a resource.
func checkWord(placeholder string) func(string) (string, error) {
	if placeholder != "<PATH>" {
		return nil
	}
	return func(s string) (string, error) { return s, nonEmpty(s) }
}

// give records an argument as present; only a list may come twice.
func (l *level) give(name string) error {
	at := slices.Index(l.given, name)
	if at < 0 {
		l.given = append(l.given, name)
		return nil
	}
	flag := l.flag(name)
	if isList(flag) {
		return nil
	}
	l.given = slices.Delete(l.given, at, at+1)
	return fail(fmt.Sprintf("the argument '%s' cannot be used multiple times", flagName(flag)), usageLine(l.cmd, nil))
}

// finish checks what the innermost command as a whole was given.
func (l *level) finish() error {
	if err := l.resolve(); err != nil {
		return err
	}
	if l.cmd.HasSubCommands() {
		if len(l.given) == 0 {
			return nil // the command prints its help
		}
		var subs []string
		for _, sub := range l.cmd.Commands() {
			subs = append(append(subs, sub.Name()), sub.Aliases...)
		}
		return fail(fmt.Sprintf("'%s' requires a subcommand but one was not provided\n  [subcommands: %s]",
			programPath(l.cmd), strings.Join(subs, ", ")), usageLine(l.cmd, nil))
	}

	excludes := func(name, other string) bool {
		if flag := l.flag(name); flag != nil {
			return slices.Contains(flag.Annotations[conflicts], other)
		}
		return l.cmd.Annotations[name+conflicts] == other
	}
	for _, name := range l.given {
		for _, other := range l.given {
			if excludes(name, other) || excludes(other, name) {
				used := slices.DeleteFunc(l.visible(), func(s string) bool { return s == other })
				return fail(fmt.Sprintf("the argument '%s' cannot be used with '%s'", l.shown(name), l.shown(other)), usageLine(l.cmd, used))
			}
		}
	}

	var missing, lines []string
	for _, name := range requiredFlags(l.cmd) {
		if !slices.Contains(l.given, name) {
			missing, lines = append(missing, name), append(lines, l.shown(name))
		}
	}
	for _, name := range argNames(l.cmd) {
		unless := l.cmd.Annotations[name+conflicts]
		if !slices.Contains(l.given, name) && (name[0] == '<' || unless != "" && !slices.Contains(l.given, unless)) {
			missing, lines = append(missing, name), append(lines, asRequired(name))
		}
	}
	if missing == nil {
		return nil
	}
	return fail("the following required arguments were not provided:\n  "+strings.Join(lines, "\n  "),
		usageLine(l.cmd, append(l.visible(), missing...)))
}

// unwantedValueUsage is the usage line of "--json=1". Only here clap also counts
// its implicit group of the command's own arguments as used, and shows it as
// "<A|B|--c>" in place of them.
func (l *level) unwantedValueUsage(name string) string {
	used := append(l.visible(), name)
	builtin := []string{"help"}
	if !l.cmd.HasParent() {
		builtin = append(builtin, "version")
	}
	inherited := l.cmd.InheritedFlags()
	own := func(name string) bool { return !slices.Contains(builtin, name) && inherited.Lookup(name) == nil }
	if !slices.ContainsFunc(l.given, own) {
		return usageLine(l.cmd, used)
	}
	var group []string
	for _, arg := range argNames(l.cmd) {
		group = append(group, strings.Trim(arg, "<[]>"))
	}
	flags := l.cmd.Flags()
	if !l.cmd.HasParent() {
		flags = l.cmd.PersistentFlags()
	}
	flags.SortFlags = false
	flags.VisitAll(func(f *pflag.Flag) {
		if own(f.Name) {
			group = append(group, flagName(f))
		}
	})
	line := "Usage: " + programPath(l.cmd)
	for i, name := range used {
		if !own(name) && !slices.Contains(used[:i], name) {
			line += " " + l.shown(name)
		}
	}
	line += " <" + strings.Join(group, "|") + ">"
	if l.cmd.HasSubCommands() {
		line += " <COMMAND>"
	}
	return line
}

func (l *level) unknownLong(name string, rest []string) error {
	_ = l.resolve()
	var tips []string
	if near := similar(name, longNames(l.cmd)); len(near) > 0 {
		best := near[len(near)-1]
		tips = []string{fmt.Sprintf("a similar argument exists: '--%s'", best)}
		// The usage line shows the flag that was probably meant.
		if flag := l.flag(best); flag != nil {
			best = flag.Name
		}
		if !slices.Contains(l.given, best) {
			l.given = append(l.given, best)
		}
	} else {
		tips = l.asValue(echo(l.cmd, "--"+name))
		at := len(rest)
		for _, sub := range l.cmd.Commands() {
			near := similar(name, longNames(sub))
			if i := slices.Index(rest, sub.Name()); len(near) > 0 && i >= 0 && i < at {
				at = i
				tips = []string{fmt.Sprintf("'%s --%s' exists", sub.Name(), near[len(near)-1])}
			}
		}
	}
	return fail(fmt.Sprintf("unexpected argument '%s' found", echo(l.cmd, "--"+name)), usageLine(l.cmd, l.visible()), tips...)
}

// echo is how a usage error quotes a word cmd did not expect. An intentional
// difference from the Rust build: under `inference` it may be a mistyped API
// key, so anything but a flag name is masked. A single short flag holds one
// character and stays.
func echo(cmd *cobra.Command, word string) string {
	for cmd.HasParent() && cmd.Parent().HasParent() {
		cmd = cmd.Parent()
	}
	if cmd.Name() != "inference" || word == "" || word[:min(1, len(word))] == "-" && utf8.RuneCountInString(word) == 2 && utf8.ValidString(word) {
		return word
	}
	if name, ok := strings.CutPrefix(word, "--"); ok {
		known := cmd.Root().Flags().Lookup(name) != nil // --version
		for _, c := range append(slices.Clone(cmd.Commands()), cmd) {
			known = known || slices.Contains(longNames(c), name)
		}
		if known {
			return word
		}
	}
	return "***"
}

// asValue is the tip for a word that looks like a flag.
func (l *level) asValue(tok string) []string {
	if len(argNames(l.cmd)) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("to pass '%s' as a value, use '-- %s'", tok, tok)}
}

// visible lists the given arguments a usage line may show.
func (l *level) visible() []string {
	return slices.DeleteFunc(slices.Clone(l.given), func(name string) bool {
		flag := l.flag(name)
		return flag != nil && flag.Hidden
	})
}

func (l *level) shown(name string) string {
	if flag := l.flag(name); flag != nil {
		return flagName(flag)
	}
	if name == "help" { // not a pflag until cobra executes
		return "--help"
	}
	return name
}

func (l *level) flag(name string) *pflag.Flag {
	return l.lookup(func(f *pflag.FlagSet) *pflag.Flag { return f.Lookup(name) })
}

func (l *level) lookup(find func(*pflag.FlagSet) *pflag.Flag) *pflag.Flag {
	// Persistent flags are merged into Flags only once cobra executes.
	for _, set := range []*pflag.FlagSet{l.cmd.Flags(), l.cmd.PersistentFlags(), l.cmd.InheritedFlags()} {
		if f := find(set); f != nil {
			return f
		}
	}
	return nil
}

// longNames lists every spelling of the flags of cmd, --help included, as clap
// ranks equally close ones.
func longNames(cmd *cobra.Command) []string {
	var names []string
	add := func(f *pflag.Flag) {
		if !slices.Contains(names, f.Name) {
			names = append(append(names, f.Name), f.Annotations[otherNames]...)
		}
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().VisitAll(add)
	names = append(names, "help")
	cmd.Root().PersistentFlags().VisitAll(add)
	return names
}

func isList(f *pflag.Flag) bool {
	return f != nil && strings.HasSuffix(f.Value.Type(), "Array")
}

func subcommand(cmd *cobra.Command, name string) *cobra.Command {
	for _, sub := range cmd.Commands() {
		if sub.Name() == name || sub.HasAlias(name) {
			return sub
		}
	}
	return nil
}

func invalidValue(value, shown string, choices []string) error {
	msg := fmt.Sprintf("invalid value '%s' for '%s'", value, shown)
	if value == "" {
		msg = fmt.Sprintf("a value is required for '%s' but none was supplied", shown)
	}
	if choices != nil {
		msg += "\n  [possible values: " + strings.Join(choices, ", ") + "]"
	}
	if near := similar(value, choices); len(near) > 0 {
		return fail(msg, "", fmt.Sprintf("a similar value exists: '%s'", near[len(near)-1]))
	}
	return fail(msg, "")
}

func fail(msg, usage string, tips ...string) error {
	if len(tips) > 0 {
		msg += "\n\n  tip: " + strings.Join(tips, "\n  tip: ")
	}
	if usage != "" {
		msg += "\n\n" + usage
	}
	msg = string([]rune(msg)) // a byte that is not UTF-8 prints as U+FFFD
	return usageError(msg + "\n\nFor more information, try '--help'.")
}

// similar returns the candidates clap would suggest for s, the closest last.
func similar(s string, candidates []string) []string {
	near := slices.DeleteFunc(slices.Clone(candidates), func(c string) bool { return jaro(s, c) <= 0.7 })
	slices.SortStableFunc(near, func(a, b string) int { return cmp.Compare(jaro(s, a), jaro(s, b)) })
	return near
}

// jaro is the Jaro similarity of two strings, 0 to 1.
func jaro(s, t string) float64 {
	a, b := []rune(s), []rune(t)
	window := max(max(len(a), len(b))/2-1, 0)
	taken := make([]bool, len(b))
	var matched []rune
	for i, r := range a {
		for j := max(i-window, 0); j < min(len(b), i+window+1); j++ {
			if b[j] == r && !taken[j] {
				taken[j] = true
				matched = append(matched, r)
				break
			}
		}
	}
	if len(matched) == 0 {
		return 0
	}
	swapped, k := 0, 0
	for j, r := range b {
		if taken[j] {
			if matched[k] != r {
				swapped++
			}
			k++
		}
	}
	m := float64(len(matched))
	return (m/float64(len(a)) + m/float64(len(b)) + float64(len(matched)-swapped/2)/m) / 3
}
