package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// precheck walks the arguments once for what clap does and pflag does not:
// reject a flag given twice at one command level, a value on a boolean and a
// value starting with "-"; answer --version before the subcommand; and attach
// an optional flag value written as a separate argument.
//
// It stops at anything it does not know and leaves the error to cobra.
func precheck(root *cobra.Command, args []string) (out []string, version bool, err error) {
	out = append([]string{}, args...) // never nil: cobra would read os.Args
	cmd, seen := root, map[string]bool{}
	for i := 0; i < len(out); i++ {
		tok := out[i]
		if tok == "--" {
			break
		}
		if len(tok) < 2 || tok[0] != '-' {
			if sub := subcommand(cmd, tok); sub != nil {
				cmd, seen = sub, map[string]bool{}
			}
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
					break
				}
			} else {
				inline = j+1 < len(tok) && tok[j+1] == '='
				flag = lookup(cmd, func(f *pflag.FlagSet) *pflag.Flag { return f.ShorthandLookup(tok[j : j+1]) })
				if tok[j] == 'h' {
					break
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
				switch {
				case flag.NoOptDefVal != "": // optional value
					if !hyphen {
						out[i] = tok + "=" + next
						out = slices.Delete(out, i+1, i+2)
					}
				case hyphen:
					return out, false, fmt.Errorf("a value is required for '--%s' but none was supplied", flag.Name)
				default:
					i++
				}
			}
			break
		}
	}
	return out, false, nil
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
