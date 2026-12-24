package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

func (a *app) pruneLockCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prune-lock",
		Short: "Prune skill lock entries whose skill is no longer on disk (skills only)",
		Long:  "Disk-driven and lock-only: never deletes skill files or edits agent config. Defaults to a dry-run; pass --yes to write. Scope follows -g/-p/--all.",
		Args:  cobra.NoArgs,
	}
	cmd.RunE = a.run(func(c *Context, _ []string) error {
		yes, _ := cmd.Flags().GetBool("yes")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		return pruneLock(c, dryRun || !yes)
	})
	f := cmd.Flags()
	f.Bool("dry-run", false, "Force a preview even when --yes is also passed. prune-lock already previews without --yes, so this only matters alongside it")
	f.BoolP("yes", "y", false, "Actually write the pruned lock. Without it prune-lock only previews")
	return cmd
}

func pruneLock(c *Context, dryRun bool) error {
	log, kind, root := c.Log(), c.Scope.Kind(), c.Scope.ProjectRoot()
	global, project := model.WriteScope{}, model.WriteScope{ProjectRoot: root}
	run := skills.Prune
	if dryRun {
		run = skills.PreviewPrune
	}
	pruned := []string{}
	// Both locks must be plannable before either is written.
	if !dryRun && kind == model.Both && root != "" {
		for _, scope := range []model.WriteScope{global, project} {
			if _, err := skills.PreviewPrune(scope); err != nil {
				return withCause(err)
			}
		}
	}
	if kind != model.ProjectOnly {
		log.Debugf("Pruning global skill lock (dry_run=%t)", dryRun)
		names, err := run(global)
		if err != nil {
			return withCause(err)
		}
		pruned = append(pruned, names...)
	}
	if kind != model.GlobalOnly {
		if root == "" {
			if kind == model.ProjectOnly {
				return errors.New("project root is required for project skill lock pruning")
			}
			log.Debugf("Skipping project skill lock prune: no project root")
			return pruneReport(c, pruned, dryRun, "")
		}
		log.Debugf("Pruning project skill lock (dry_run=%t)", dryRun)
		names, err := run(project)
		if err != nil {
			// What the global lock lost is still reported.
			if !dryRun && len(pruned) > 0 {
				if failed := pruneReport(c, pruned, dryRun, err.Error()); failed != nil {
					return failed
				}
				c.NoteAnswerOnStdout()
			}
			return withCause(err)
		}
		pruned = append(pruned, names...)
	}
	return pruneReport(c, pruned, dryRun, "")
}

// withCause names the underlying failure a second time, as the cause.
func withCause(err error) error {
	var p skills.PruneError
	if errors.As(err, &p) {
		return &model.ContextError{Context: p.Error(), Cause: errors.New(p.Cause)}
	}
	return err
}

func pruneReport(c *Context, pruned []string, dryRun bool, failure string) error {
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			Pruned []string `json:"pruned"`
			DryRun bool     `json:"dryRun"`
			Error  string   `json:"error,omitempty"`
		}{pruned, dryRun, failure})
	}
	if len(pruned) == 0 {
		fmt.Fprintln(c.Stdout, "No orphaned lock entries.")
	} else {
		verb := "pruned"
		if dryRun {
			verb = "would prune"
		}
		fmt.Fprintf(c.Stdout, "%s %d lock entry(ies):\n", verb, len(pruned))
		for _, key := range pruned {
			fmt.Fprintf(c.Stdout, "  %s\n", key)
		}
		if dryRun {
			fmt.Fprintln(c.Stdout, "re-run with --yes to write the pruned lock")
		}
	}
	if failure != "" {
		fmt.Fprintf(c.Stdout, "error after a partial prune: %s\n", failure)
	}
	return nil
}
