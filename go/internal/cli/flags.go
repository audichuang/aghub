package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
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

// sameResource reports whether value is name or its singular.
func sameResource(name, value string) bool {
	r, ok := resourceNames[value]
	return ok && r == resourceNames[name]
}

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

// checker is a flag value whose bad part the usage error quotes.
type checker interface {
	checkValue(string) (bad string, err error)
}

func (v checked) parts(s string) []string {
	if v.split {
		return strings.Split(s, ",")
	}
	return []string{s}
}

func (v checked) checkValue(s string) (string, error) {
	for _, value := range v.parts(s) {
		if err := v.check(value); err != nil {
			return value, err
		}
	}
	return "", nil
}

func (v checked) Set(s string) error {
	if _, err := v.checkValue(s); err != nil {
		return err
	}
	if v.one != nil {
		*v.one = s
	} else {
		*v.list = append(*v.list, v.parts(s)...)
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

// seconds is a number read like Rust's u64: decimal only, a plus sign allowed.
type seconds uint64

func (v *seconds) checkValue(s string) (string, error) {
	digits := strings.TrimPrefix(s, "+")
	switch {
	case s == "":
		return s, errors.New("cannot parse integer from empty string")
	case digits == "" || strings.Trim(digits, "0123456789") != "":
		return s, errors.New("invalid digit found in string")
	}
	if _, err := strconv.ParseUint(digits, 10, 64); err != nil {
		return s, errors.New("number too large to fit in target type")
	}
	return "", nil
}

func (v *seconds) Set(s string) error {
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 64)
	*v = seconds(n)
	return err
}

func (v *seconds) Type() string   { return "uint64" } // what GetUint64 asks for
func (v *seconds) String() string { return strconv.FormatUint(uint64(*v), 10) }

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

var errNoValue = errors.New("a value is required but none was supplied")

// clap refuses an empty path, as a flag value or as an argument.
func nonEmpty(s string) error {
	if s == "" {
		return errNoValue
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
	annotate(cmd, name, otherNames, alias)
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
