package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/audichuang/aghub/go/internal/model"
)

type resource int

const (
	resSkills resource = iota
	resMcps
	resSubAgents
)

var resourceNames = map[string]resource{
	"skills": resSkills, "skill": resSkills,
	"mcps": resMcps, "mcp": resMcps,
	"sub-agents": resSubAgents, "sub-agent": resSubAgents,
}

var (
	anyResource = []resource{resSkills, resMcps, resSubAgents}
	skillsOnly  = []resource{resSkills}
	mcpsOnly    = []resource{resMcps}
)

// resourceArgs expects a <RESOURCE> argument from allowed, then exactly
// names more arguments.
func resourceArgs(names int, allowed []resource) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			if r, ok := resourceNames[args[0]]; !ok || !slices.Contains(allowed, r) {
				return fmt.Errorf("invalid value '%s' for '<RESOURCE>'", args[0])
			}
		}
		return cobra.ExactArgs(1+names)(cmd, args)
	}
}

// checked is a string flag validated while parsing, so a bad value is a usage
// error. A list flag repeats, and splits on commas when split is set.
type checked struct {
	one   *string
	list  *[]string
	split bool
	check func(string) error
}

func (v checked) Set(s string) error {
	values := []string{s}
	if v.split {
		values = strings.Split(s, ",")
	}
	for _, value := range values {
		if err := v.check(value); err != nil {
			return err
		}
	}
	if v.one != nil {
		*v.one = s
	} else {
		*v.list = append(*v.list, values...)
	}
	return nil
}

func (v checked) Type() string {
	if v.list != nil {
		return "stringArray"
	}
	return "string"
}

func (v checked) String() string {
	switch {
	case v.one != nil:
		return *v.one
	case v.list != nil && len(*v.list) > 0:
		return strings.Join(*v.list, ",")
	}
	return ""
}

func isAgent(s string) error {
	_, err := model.ParseAgent(s)
	return err
}

func oneOf(allowed ...string) func(string) error {
	return func(s string) error {
		if slices.Contains(allowed, s) {
			return nil
		}
		return errors.New("possible values: " + strings.Join(allowed, ", "))
	}
}

// clap refuses an empty path, as a flag value or as an argument.
func nonEmpty(s string) error {
	if s == "" {
		return errors.New("a value is required but none was supplied")
	}
	return nil
}

func pathArg(cmd *cobra.Command, args []string) error {
	for _, arg := range args {
		if err := nonEmpty(arg); err != nil {
			return err
		}
	}
	return cobra.ExactArgs(1)(cmd, args)
}

// aliasFlag makes --alias another spelling of --name.
func aliasFlag(cmd *cobra.Command, alias, name string) {
	cmd.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, got string) pflag.NormalizedName {
		if got == alias {
			got = name
		}
		return pflag.NormalizedName(got)
	})
}

func require(cmd *cobra.Command, names ...string) {
	for _, name := range names {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err) // a flag name typo
		}
	}
}

func hidden(cmd *cobra.Command, name string) {
	if err := cmd.Flags().MarkHidden(name); err != nil {
		panic(err)
	}
}
