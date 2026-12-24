// Package cli is the command surface: global flags, the checks every command
// shares, and one file per command.
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// Version is stamped with -ldflags "-X .../internal/cli.Version=...".
var Version = "dev"

const about = "Manage Code Agent configurations"

const scopeHelp = `Scope flags (-g / -p / --all) are mutually exclusive and may appear before or after the subcommand:
  -g/--global   global config only (default)
  -p/--project  the current project only; ANY command (reads included) fails
                if no project root is found from the current directory
  --all         both scopes. Accepted by the read-only commands and by
                prune-lock, which then writes BOTH locks. Rejected by
                add/update/delete/enable/disable, transfer, reconcile,
                coverage, apply-update and 'source sync'.

'inference' and 'plugin' manage a shared store, not per-scope agent config, so
they ignore the scope flags entirely.

Output:
  Human-readable by default; --json emits the machine-readable shape.
  A --json FAILURE is JSON too: an 'error' object carrying code, message and
  retryable, on stdout, exit 1. A usage error stays exit 2 with prose instead.

Destructive commands (delete, apply-update, prune-lock, source sync, source
accept-rename, reconcile with --remove) preview by default and only write with
--yes.`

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
	a := &app{stdout: stdout, stderr: stderr}
	root := a.newRoot()
	args, version, err := precheck(root, args)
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
		return 0
	case errors.As(err, &failure):
		a.report(failure.err)
		return 1
	case errors.Is(err, errHelpShown):
		return 2
	}
	fmt.Fprintf(stderr, "error: %v\n\nFor more information, try '--help'.\n", err)
	return 2
}

// report prints a failure: under --json the envelope goes to stdout, where the
// success payload would have gone. The prose goes to stderr either way.
func (a *app) report(err error) {
	if a.json && !a.answered {
		type body struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
		}
		envelope := struct {
			Error body `json:"error"`
		}{body{Code: model.CodeCLI, Message: err.Error()}}
		var coded *model.Error
		if errors.As(err, &coded) {
			envelope.Error.Code, envelope.Error.Retryable = coded.Code, coded.Retryable()
		}
		if writeErr := output.JSON(a.stdout, envelope); writeErr != nil {
			fmt.Fprintf(a.stderr, "Error: %v\n", writeErr)
		}
	}
	fmt.Fprintf(a.stderr, "Error: %v\n", err)
}

func init() {
	cobra.EnableCommandSorting = false
}

func (a *app) newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:                "aghub-cli",
		Short:              about,
		Long:               about + "\n\n" + scopeHelp,
		SilenceErrors:      true,
		SilenceUsage:       true,
		DisableSuggestions: true,
		CompletionOptions:  cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	flags := root.PersistentFlags()
	flags.StringVarP(&a.agent, "agent", "a", "claude", `Target agent: one id, a comma-separated list, or "all"`)
	flags.BoolVarP(&a.global, "global", "g", false, "Read AND write global config only")
	flags.BoolVarP(&a.project, "project", "p", false, "Read AND write the current project's config only")
	flags.BoolVar(&a.all, "all", false, "Read both project and global scopes (read-only commands only)")
	flags.BoolVar(&a.json, "json", false, "Emit machine-readable JSON instead of human-readable output")
	flags.BoolVarP(&a.verbose, "verbose", "v", false, "Enable verbose output (to stderr)")
	root.Flags().BoolVarP(&a.version, "version", "V", false, "Print version")

	a.group(root,
		a.getCmd(), a.addCmd(), a.updateCmd(), a.deleteCmd(), a.disableCmd(),
		a.enableCmd(), a.describeCmd(), a.checkCmd(), a.applyUpdateCmd(),
		a.pruneLockCmd(), a.repairCmd(), a.pluginCmd(), a.sourceCmd(),
		a.inferenceCmd(), a.agentsCmd(), a.transferCmd(), a.reconcileCmd(),
		a.coverageCmd(), a.doctorCmd(), a.skillUsageCmd(),
	)
	root.SetHelpCommand(a.helpCmd())
	return root
}

// group makes cmd a parent of subs: run without one it prints help and exits 2.
func (a *app) group(cmd *cobra.Command, subs ...*cobra.Command) *cobra.Command {
	cmd.AddCommand(subs...)
	if cmd.Name() != "aghub-cli" { // the root's help is set in newRoot
		cmd.AddCommand(a.helpCmd())
	}
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return fmt.Errorf("unrecognized subcommand '%s'", args[0])
		}
		cmd.SetOut(a.stderr)
		if err := cmd.Help(); err != nil {
			return err
		}
		return errHelpShown
	}
	return cmd
}

func (a *app) helpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help [COMMAND]",
		Short: "Print this message or the help of the given subcommand(s)",
		RunE: func(cmd *cobra.Command, args []string) error {
			target, rest, err := cmd.Parent().Find(args)
			if err != nil || len(rest) > 0 {
				return fmt.Errorf("unrecognized subcommand '%s'", strings.Join(args, " "))
			}
			target.InitDefaultHelpFlag()
			return target.Help()
		},
	}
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

	c := &Context{
		Stdout: a.stdout, Stderr: a.stderr, JSON: a.json, Verbose: a.verbose,
		Path: path, Agents: selection,
		AgentList: strings.Contains(a.agent, ",") || len(selection.List) > 1,
		app:       a,
	}
	if policy := scopePolicies[path]; policy != nil {
		c.Scope, err = resolveScope(a.globals, *policy, findRoot)
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

// stub is the handler of every command that is not ported yet.
func stub(c *Context, _ []string) error {
	return fmt.Errorf("`aghub-cli %s` is not implemented in the Go build yet", c.Path)
}
