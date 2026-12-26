// Package cli is the command surface: global flags, the checks every command
// shares, and one file per command.
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/update"
)

// Version is stamped with -ldflags "-X .../internal/cli.Version=...".
var Version = "dev"

// Program is the file name of argv[0], which clap's usage lines carry: renamed
// copies show their own name, and on Windows ".exe" when invoked with it.
var Program = "aghub-cli"

const about = "Manage Code Agent configurations"

const agentAllError = "--agent all is accepted by `get`, `doctor --verify-links` and `source sync` only. " +
	"This command takes a single agent (or ignores -a entirely)."

type globals struct {
	agent                  string
	global, project, all   bool
	json, verbose, version bool
}

type app struct {
	globals
	stdout, stderr io.Writer
	answered       bool
	longHelp       bool // --help or the help subcommand, not -h
	hint           func() string
	blocked        atomic.Bool // a source no route got to; set by the goroutines that fetch
	zipped         sync.Map    // source -> why git's ZIP stood in for it
	repositories   func() *update.Repository
	signals        signals
}

// Context is what a command gets once the shared checks have passed.
type Context struct {
	Stdout, Stderr io.Writer
	JSON, Verbose  bool
	Path           string // e.g. "source sync"
	Scope          Scope  // zero for the scope-free commands
	Agents         model.AgentSelection
	// AgentList is set for a syntactic list even when it dedups to one agent,
	// so equivalent inputs keep the same output shape.
	AgentList bool
	app       *app
}

// NoteAnswerOnStdout says stdout already carries the whole answer (a batch
// envelope, say), so the error returned next only sets the exit code.
func (c *Context) NoteAnswerOnStdout() { c.app.answered = true }

type handler func(c *Context, args []string) error

// runtimeError separates a command's failure (exit 1) from a usage error
// (exit 2), which is everything else cobra returns.
type runtimeError struct{ err error }

func (e runtimeError) Error() string { return e.err.Error() }

var errHelpShown = errors.New("help shown")

// Run executes one invocation and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	a := &app{}
	a.stdout, a.stderr = gate{stdout, &a.signals.got}, gate{stderr, &a.signals.got}
	code := a.execute(args, a.stdout, a.stderr)
	a.signals.over()
	return code
}

func (a *app) execute(args []string, stdout, stderr io.Writer) int {
	root := a.newRoot()
	args, version, err := a.precheck(root, args)
	if err == nil {
		if version {
			fmt.Fprintf(stdout, "aghub-cli %s\n", Version)
			return 0
		}
		root.SetArgs(args)
		root.SetOut(stdout)
		root.SetErr(stderr)
		err = root.Execute()
	}
	var failure runtimeError
	switch {
	case err == nil:
		a.sayHint(nil)
		return 0
	case errors.As(err, &failure):
		a.report(failure.err)
		a.sayHint(failure.err)
		return 1
	case errors.Is(err, errHelpShown):
		return 2
	}
	fmt.Fprintf(stderr, "error: %v\n", err)
	return 2
}

// report prints a failure: under --json the envelope goes to stdout, where the
// success payload would have gone. The prose goes to stderr either way.
func (a *app) report(err error) {
	chain := errorChain(err)
	if a.json && !a.answered {
		type body struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
		}
		envelope := struct {
			Error body `json:"error"`
		}{body{Code: model.CodeCLI, Message: strings.Join(chain, ": ")}}
		var coded *model.Error
		if errors.As(err, &coded) {
			envelope.Error.Code, envelope.Error.Retryable = coded.Code, coded.Retryable()
		}
		if writeErr := output.JSON(a.stdout, envelope); writeErr != nil {
			fmt.Fprintf(a.stderr, "Error: %v\n", writeErr)
		}
	}
	fmt.Fprintf(a.stderr, "Error: %s\n", chain[0])
	if causes := chain[1:]; len(causes) == 1 {
		fmt.Fprintf(a.stderr, "\nCaused by:\n    %s\n", strings.ReplaceAll(causes[0], "\n", "\n    "))
	} else if len(causes) > 1 {
		fmt.Fprint(a.stderr, "\nCaused by:\n")
		for i, cause := range causes {
			fmt.Fprintf(a.stderr, "%5d: %s\n", i, strings.ReplaceAll(cause, "\n", "\n       "))
		}
	}
}

// errorChain is a failure and what caused it, outermost first. The I/O and JSON
// errors of the Rust build wrap the error whose message they repeat.
func errorChain(err error) []string {
	if c, ok := err.(*model.ContextError); ok {
		return append([]string{c.Context}, errorChain(c.Cause)...)
	}
	chain := []string{err.Error()}
	if coded, ok := err.(*model.Error); ok {
		// A busy mutation lock is an I/O error with its own code.
		for code, prefix := range map[string]string{model.CodeIO: "IO error: ", model.CodeMutationLockBusy: "IO error: ", model.CodeJSONParse: "JSON parsing error: "} {
			if cause, ok := strings.CutPrefix(coded.Message, prefix); ok && coded.Code == code {
				chain = append(chain, cause)
			}
		}
	}
	return chain
}

func init() {
	cobra.EnableCommandSorting = false
	cobra.MousetrapHelpText = "" // cobra would refuse to run when started from Explorer
}

func (a *app) newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:                "aghub-cli",
		Short:              about,
		SilenceErrors:      true,
		SilenceUsage:       true,
		DisableSuggestions: true,
		CompletionOptions:  cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	flags := root.PersistentFlags()
	flags.StringVarP(&a.agent, "agent", "a", "claude", "Target agent: one id, a comma-separated list, or \"all\".\n\nA LIST fans the command out across those agents (get, add, update, delete, enable, disable, `source sync`, `doctor --verify-links`). \"all\" is accepted by `get`, `doctor --verify-links` and `source sync` (which fans install/relink out to every agent that can hold a skill in the scope); add/update/delete/enable/disable REJECT it — pass a comma-separated list there. Every other command is single-agent or agent-independent and ignores it.")
	flags.BoolVarP(&a.global, "global", "g", false, "Read AND write global config only.\n\nThis is the default for every command EXCEPT the cross-scope diagnostics `doctor`, `check`, `source list` and `source diff`, which span global + the current project unless you narrow them, and `source sync`, which needs an explicit -g or -p.")
	flags.BoolVarP(&a.project, "project", "p", false, "Read AND write the current project's config only")
	flags.BoolVar(&a.all, "all", false, "Read both project and global scopes (read-only commands only)")
	flags.BoolVar(&a.json, "json", false, "Emit machine-readable JSON instead of human-readable output")
	flags.BoolVarP(&a.verbose, "verbose", "v", false, "Enable verbose output (to stderr)")
	root.Flags().BoolVarP(&a.version, "version", "V", false, "Print version")

	a.group(root,
		a.getCmd(), a.withSkills(a.addCmd(), addSkill), a.withSkills(a.updateCmd(), updateSkill), a.deleteCmd(), a.disableCmd(),
		a.enableCmd(), a.describeCmd(), a.checkCmd(), a.applyUpdateCmd(),
		a.pruneLockCmd(), a.repairCmd(), a.pluginCmd(), a.sourceCmd(),
		a.inferenceCmd(), a.agentsCmd(), a.transferCmd(), a.reconcileCmd(),
		a.coverageCmd(), a.doctorCmd(), a.skillUsageCmd(), a.auditCmd(),
	)
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		fmt.Fprint(cmd.OutOrStdout(), helpText(cmd, a.longHelp))
	})
	return root
}

// group makes cmd a parent of subs: run without one it prints help and exits 2.
func (a *app) group(cmd *cobra.Command, subs ...*cobra.Command) *cobra.Command {
	cmd.AddCommand(subs...)
	// precheck resolves "help <COMMAND>"; this is only its own help and listing.
	help := &cobra.Command{Use: "help [COMMAND]...", Short: "Print this message or the help of the given subcommand(s)"}
	argHelp(help, "[COMMAND]...", "Print help for the subcommand(s)")
	cmd.AddCommand(help)
	cmd.SetHelpCommand(help)
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		cmd.SetOut(a.stderr)
		if err := cmd.Help(); err != nil {
			return err
		}
		return errHelpShown
	}
	return cmd
}

// run wraps a command with the checks shared by all of them, in the Rust
// order: scope exclusivity, --agent list, --agent ids, "all", scope policy.
func (a *app) run(h handler) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		c, err := a.preflight(cmd)
		if err == nil {
			err = h(c, args)
		}
		if err != nil {
			return runtimeError{err}
		}
		return nil
	}
}

// takesAgentList is true for the commands that fan out across an --agent list;
// elsewhere a list would be silently dropped.
func takesAgentList(cmd *cobra.Command, path string) bool {
	switch path {
	case "get", "add", "update", "delete", "enable", "disable", "source sync":
		return true
	case "doctor":
		verify, _ := cmd.Flags().GetBool("verify-links")
		return verify
	}
	return false
}

func commandPath(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), "aghub-cli ")
}

func (a *app) preflight(cmd *cobra.Command) (*Context, error) {
	path := commandPath(cmd)
	var picked []string
	for _, f := range []struct {
		set  bool
		name string
	}{{a.global, "-g/--global"}, {a.project, "-p/--project"}, {a.all, "--all"}} {
		if f.set {
			picked = append(picked, f.name)
		}
	}
	if len(picked) > 1 {
		return nil, fmt.Errorf("scope flags are mutually exclusive; got %s", strings.Join(picked, " and "))
	}
	if strings.Contains(a.agent, ",") && !takesAgentList(cmd, path) {
		return nil, errors.New("this command does not take an --agent list; pass a single agent or omit -a " +
			"(lists work with: get, add, update, delete, enable, disable, `source sync`, `doctor --verify-links`)")
	}
	selection, err := model.ParseAgentSelection(a.agent)
	if err != nil {
		return nil, fmt.Errorf("invalid --agent: %w", err)
	}

	group, _, _ := strings.Cut(path, " ")
	switch {
	case group == "plugin":
		if len(selection.List) != 1 || selection.List[0] != model.Claude {
			return nil, errors.New("Plugin management is only supported for Claude Code. Use -a claude")
		}
	case selection.All:
		switch path {
		case "add", "update", "delete", "enable", "disable", "describe", "check", "repair", "prune-lock":
			return nil, errors.New(agentAllError)
		}
	}

	if group == "plugin" {
		a.stopOnSignal()
	}
	c := &Context{
		Stdout: a.stdout, Stderr: a.stderr, JSON: a.json, Verbose: a.verbose,
		Path: path, Agents: selection,
		AgentList: strings.Contains(a.agent, ",") || len(selection.List) > 1,
		app:       a,
	}
	// The Rust CLI names the agent before it resolves the scope.
	switch path {
	case "get", "describe", "add", "update", "delete", "enable", "disable":
		if !selection.All && !c.AgentList {
			c.Log().Debugf("Agent type: %s", a.agent)
		} else if c.AgentList && path != "get" && resourceNames[cmd.Flags().Arg(0)] == resSubAgents {
			return nil, errors.New("sub-agent add/update/delete take a single agent; pass one -a <id> (no comma list)")
		}
	}
	if policy := scopePolicies[path]; policy != nil {
		c.Scope, err = resolveScope(a.globals, *policy, findRoot)
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}
