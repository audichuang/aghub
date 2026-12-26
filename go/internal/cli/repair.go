package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

func (a *app) repairCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "repair [NAME]",
		Short: "Repair a skill's on-disk layout: migrate, relink, or reconcile it",
		Long:  "One verb for every non-conformant shape — from inside an agent session you know the skill is misbehaving, not which shape you hit. Omit <NAME> to repair every skill the lock names at this scope. Defaults to a dry-run; pass --yes to apply. Exits 1 when something was refused.",
		Args:  cobra.MaximumNArgs(1),
	}
	cmd.RunE = a.run(func(c *Context, args []string) error { return runRepair(c, cmd, args) })
	cmd.Aliases = []string{"migrate"}
	cmd.Flags().BoolP("yes", "y", false, "Actually write. Without it repair only previews")
	argHelp(cmd, "[NAME]", "Skill to repair. Omitted = every skill the lock names at this scope")
	return cmd
}

func runRepair(c *Context, cmd *cobra.Command, args []string) error {
	scope, err := c.Scope.WriteScope()
	if err != nil {
		return err
	}
	var name *string
	if len(args) > 0 {
		name = &args[0]
	}
	yes, _ := cmd.Flags().GetBool("yes")
	// The Rust CLI prints every path lossily; the lock warnings carry them too.
	warnf := lock.Warnf
	defer func() { lock.Warnf = warnf }()
	lock.Warnf = func(format string, args ...any) { warnf("%s", plugins.Lossy(fmt.Sprintf(format, args...))) }
	reports, err := skills.Mutation{Scope: scope, Log: c.Log()}.Repair(name, !yes)
	if err != nil {
		return err
	}
	if c.JSON {
		for i := range reports {
			r := &reports[i]
			// serde cannot write a path that is not UTF-8 and the Rust CLI
			// unwraps that: it panics, after the repair has already run.
			if !utf8.ValidString(fmt.Sprint(r.Master, r.Referrers, r.Unlinked, r.Shape)) {
				fmt.Fprintf(c.Stderr, "\nthread 'main' (%d) panicked at crates/cli/src/commands/repair.rs:40:43:\n"+
					"called `Result::unwrap()` on an `Err` value: Error(\"path contains invalid UTF-8 characters\", line: 0, column: 0)\n"+
					"note: run with `RUST_BACKTRACE=1` environment variable to display a backtrace\n", os.Getpid())
				os.Exit(101)
			}
			r.Outcome.Reason = plugins.Lossy(r.Outcome.Reason)
		}
		label := "global"
		if scope.ProjectRoot != "" {
			label = "project"
		}
		err = output.JSON(c.Stdout, struct {
			DryRun bool                  `json:"dry_run"`
			Scope  string                `json:"scope"`
			Skills []skills.RepairReport `json:"skills"`
		}{!yes, label, reports})
		if err != nil {
			return err
		}
	} else {
		var text strings.Builder
		renderRepair(&text, reports, !yes)
		fmt.Fprint(c.Stdout, plugins.Lossy(text.String()))
	}
	for _, r := range reports {
		if r.Outcome.Kind == skills.Refused || r.Outcome.Kind == skills.Failed {
			// The report already says what and why: exit 1, nothing on stderr.
			c.NoteAnswerOnStdout()
			c.app.stderr = io.Discard
			return errors.New("repair left skills unresolved")
		}
	}
	return nil
}

var repairLabels = map[string]string{
	skills.Conformant: "  ok        ", skills.Migrated: "  migrated  ", skills.Relinked: "  relinked  ",
	skills.Reconciled: "  reconciled ", skills.Tidied: "  tidied    ",
	skills.Refused: "  REFUSED   ", skills.Failed: "  FAILED    ",
}

func renderRepair(w io.Writer, reports []skills.RepairReport, dryRun bool) {
	if len(reports) == 0 {
		fmt.Fprintln(w, "Nothing to repair.")
		return
	}
	if dryRun {
		fmt.Fprint(w, "Preview only — re-run with --yes to apply.\n\n")
	}
	for _, r := range reports {
		tail := ""
		if r.Outcome.Kind == skills.Migrated {
			tail = "  -> " + paths.Native(r.Master)
		}
		fmt.Fprintf(w, "%s%s%s\n", repairLabels[r.Outcome.Kind], r.Name, tail)
		if r.Outcome.Kind == skills.Refused || r.Outcome.Kind == skills.Failed {
			fmt.Fprintf(w, "            why: %s\n            fix: %s\n", r.Outcome.Reason, r.Outcome.Fix)
		}
		for _, p := range r.Referrers {
			fmt.Fprintf(w, "            link: %s\n", paths.Native(p))
		}
		for _, p := range r.Unlinked {
			fmt.Fprintf(w, "            unlinked: %s\n", paths.Native(p))
		}
		if r.Quarantined != nil {
			fmt.Fprintf(w, "            kept:  %s\n", paths.Native(*r.Quarantined))
		}
		// A refusal changed nothing, so it has nothing "still shared".
		if len(r.Fused) > 0 && r.Outcome.Kind != skills.Refused {
			ids := make([]string, len(r.Fused))
			for i, id := range r.Fused {
				ids[i] = string(id)
			}
			fmt.Fprintf(w, "            still shared by: %s (no private skills dir)\n", strings.Join(ids, ", "))
		}
	}
}
