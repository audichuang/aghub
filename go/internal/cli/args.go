package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// greedyValues marks a flag that takes every following word (clap's
// num_args = 1..), unless its value was attached with "=".
const greedyValues = "greedy"

func greedy(cmd *cobra.Command, name string) {
	if err := cmd.Flags().SetAnnotation(name, greedyValues, []string{}); err != nil {
		panic(err) // a flag name typo
	}
}

// precheck walks the arguments once for what clap does and pflag does not:
// reject a flag given twice at one command level, a value on a boolean and a
// value starting with "-"; answer --version before the subcommand; hand a greedy
// flag the words that follow it; and act on a help request where it stands, so
// that only what comes before it can be an error.
//
// It stops at anything it does not know and leaves the error to cobra.
func (a *app) precheck(root *cobra.Command, args []string) (out []string, version bool, err error) {
	out = append([]string{}, args...) // never nil: cobra would read os.Args
	cmd, seen := root, map[string]bool{}
	var words []string // cmd's positional arguments so far
	for i := 0; i < len(out); i++ {
		tok := out[i]
		if tok == "--" {
			break
		}
		if len(tok) < 2 || tok[0] != '-' {
			if !cmd.HasSubCommands() {
				words = append(words, tok)
				continue
			}
			sub := subcommand(cmd, tok)
			if sub == nil {
				return out, false, fmt.Errorf("unrecognized subcommand '%s'", tok)
			}
			if sub.Name() == "help" {
				for _, name := range out[i+1:] {
					if sub = subcommand(cmd, name); sub == nil {
						return out, false, fmt.Errorf("unrecognized subcommand '%s'", name)
					}
					cmd = sub
				}
				a.longHelp = true
				return append(out[:i], append(out[i+1:], "--help")...), false, nil
			}
			cmd, seen = sub, map[string]bool{}
			continue
		}

		long := strings.HasPrefix(tok, "--")
		for j := 1; j < len(tok); j++ {
			var flag *pflag.Flag
			var inline bool
			if long {
				var name string
				name, _, inline = strings.Cut(tok[2:], "=")
				flag = lookup(cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.Lookup(name) })
				if name == "help" {
					if inline {
						return out, false, errors.New("unexpected value for '--help' found; no more were expected")
					}
					a.longHelp = true
					return append(out[:i], "--help"), false, checkWords(cmd, words)
				}
			} else {
				inline = j+1 < len(tok) && tok[j+1] == '='
				flag = lookup(cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.ShorthandLookup(tok[j : j+1]) })
				if tok[j] == 'h' {
					return append(out[:i], "--help"), false, checkWords(cmd, words)
				}
			}
			if flag == nil {
				return out, false, nil
			}
			kind := flag.Value.Type()
			if seen[flag.Name] && !strings.HasSuffix(kind, "Array") && !strings.HasSuffix(kind, "Slice") {
				return out, false, fmt.Errorf("the argument '--%s' cannot be used multiple times", flag.Name)
			}
			seen[flag.Name] = true

			if kind == "bool" {
				if inline {
					return out, false, fmt.Errorf("unexpected value for '--%s' found; no more were expected", flag.Name)
				}
				if cmd == root && flag.Name == "version" {
					return out, true, nil
				}
				if long {
					break
				}
				continue
			}

			attached := inline || (!long && j+1 < len(tok))
			if !attached && i+1 < len(out) {
				next := out[i+1]
				hyphen := len(next) > 1 && next[0] == '-'
				if hyphen {
					return out, false, fmt.Errorf("a value is required for '--%s' but none was supplied", flag.Name)
				}
				i++
				if _, ok := flag.Annotations[greedyValues]; ok {
					for i+1 < len(out) && !(len(out[i+1]) > 1 && out[i+1][0] == '-') {
						i++
						out[i] = "--" + flag.Name + "=" + out[i]
					}
				}
			}
			break
		}
	}
	return out, false, nil
}

// checkWords validates the positionals seen before a help flag; missing ones are
// fine there, so stand-ins fill them up.
func checkWords(cmd *cobra.Command, words []string) error {
	if len(words) == 0 {
		return nil
	}
	for len(words) < len(strings.Fields(cmd.Use))-1 {
		words = append(words, "x")
	}
	return cmd.Args(cmd, words)
}

func subcommand(cmd *cobra.Command, name string) *cobra.Command {
	for _, sub := range cmd.Commands() {
		if sub.Name() == name || sub.HasAlias(name) {
			return sub
		}
	}
	return nil
}

func lookup(cmd *cobra.Command, find func(*pflag.FlagSet) *pflag.Flag) *pflag.Flag {
	// Persistent flags are merged into Flags only once cobra executes.
	for _, set := range []*pflag.FlagSet{cmd.Flags(), cmd.PersistentFlags(), cmd.InheritedFlags()} {
		if f := find(set); f != nil {
			return f
		}
	}
	return nil
}
