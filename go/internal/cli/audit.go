package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/audit"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
	"github.com/audichuang/aghub/go/internal/skills"
)

// audit exists in the Go build only, so it is classified here rather than in
// the table that mirrors Rust.
func init() { scopePolicies["audit"] = readBothByDefault }

func (a *app) auditCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "audit [NAME]",
		Short: "Look for known warning signs in installed skills or a folder (read-only)",
		Long: "Static checks of the files: it changes nothing, runs nothing and makes no network request. It cannot show that a skill is safe; it can only report known warning signs. " +
			"Without NAME or --path every skill in the agents' skill folders and the Master store is checked (Claude Code plugin skills are not; point --path at them). " +
			"Scope defaults to BOTH global and the current project, like `doctor`.\n\n" +
			"Exit code 0 when nothing blocks, 1 when there is a block finding (or the check could not run).",
		Args: cobra.MaximumNArgs(1),
		RunE: a.run(func(c *Context, args []string) error {
			return runAudit(c, args, path)
		}),
	}
	f := cmd.Flags()
	f.Var(checked{one: &path, check: nonEmpty}, "path", "Check this folder instead of the installed skills")
	valued(cmd, "path", "<DIR>")
	annotate(cmd, "path", conflicts, "[NAME]")
	argHelp(cmd, "[NAME]", "Installed skill to check; all of them when omitted")
	return cmd
}

type auditTarget struct {
	name, scope, dir string
}

type auditResult struct {
	Name  string `json:"name"`
	Scope string `json:"scope"` // "global", "project", "" for --path
	Path  string `json:"path"`
	audit.Report
}

// installedSkills is every skill folder an agent reads or the Master store
// holds, each once however many links lead to it.
func installedSkills(scope model.WriteScope, seen map[string]bool) ([]auditTarget, error) {
	root, label, kind := scope.ProjectRoot, "project", model.ProjectOnly
	if root == "" {
		label, kind = "global", model.GlobalOnly
	}
	store := skills.MasterStoreDir(scope)
	var dirs []string
	for _, d := range agents.All {
		dirs = append(dirs, d.SkillReadPaths(root, kind)...)
	}
	// Last, so that a skill is shown where an agent reads it.
	dirs = append(dirs, store)
	var out []auditTarget
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		entries, err := paths.ReadDir(dir)
		if err != nil {
			// Missing, a file, or a link that leads nowhere.
			if info, statErr := os.Stat(dir); statErr != nil && errors.Is(statErr, os.ErrNotExist) || statErr == nil && !info.IsDir() {
				return nil
			}
			return model.IOError(err)
		}
		for _, entry := range entries {
			// The store's dot entries are aghub's own bookkeeping.
			if dir == store && strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			path := paths.Join(dir, entry.Name())
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				continue
			}
			resolved := paths.ResolveExisting(path)
			if seen[resolved] {
				continue
			}
			if paths.Exists(paths.Join(path, "SKILL.md")) || paths.Exists(paths.Join(path, "skill.md")) {
				seen[resolved] = true
				name := entry.Name()
				if parsed, err := skill.ParseSkillDir(path); err == nil {
					name = parsed.Name
				}
				out = append(out, auditTarget{name, label, path})
			} else if depth < 4 {
				// A group folder. seen is for skills only, so depth ends a cycle.
				if err := walk(path, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, dir := range dirs {
		if dir != "" {
			if err := walk(dir, 0); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func runAudit(c *Context, args []string, path string) error {
	var targets []auditTarget
	if path != "" {
		targets = []auditTarget{{name: filepath.Base(paths.ResolveExisting(path)), dir: path}}
	} else {
		seen := map[string]bool{}
		for _, scope := range readScopes(c.Scope) {
			found, err := installedSkills(scope, seen)
			if err != nil {
				return err
			}
			targets = append(targets, found...)
		}
	}
	if len(args) == 1 {
		name := args[0]
		var matched []auditTarget
		for _, t := range targets {
			if folder := filepath.Base(t.dir); t.name == name || folder == name || folder == sanitize.Name(name) {
				matched = append(matched, t)
			}
		}
		if targets = matched; targets == nil {
			return model.ResourceNotFound("skill", name)
		}
	}

	results := []auditResult{}
	blocked := 0
	for _, t := range targets {
		report, err := audit.Scan(t.dir)
		if err != nil {
			return &model.ContextError{Context: "cannot read " + paths.Native(t.dir), Cause: errors.New(model.IOMessage(err))}
		}
		if report.Count(audit.Block) > 0 {
			blocked++
		}
		results = append(results, auditResult{t.name, t.scope, t.dir, report})
	}
	gate := func() error {
		if blocked == 0 {
			return nil
		}
		return fmt.Errorf("%d skill(s) with a block finding — see the report above", blocked)
	}
	if c.JSON {
		if err := output.JSON(c.Stdout, struct {
			Skills []auditResult `json:"skills"`
		}{results}); err != nil {
			return err
		}
		c.NoteAnswerOnStdout()
		return gate()
	}
	if err := printAudit(c.Stdout, results, path != "" || len(args) == 1); err != nil {
		return err
	}
	return gate()
}

// printAudit shows everything about a skill that was asked for by name, and in
// a sweep only the ones with something to act on.
func printAudit(w io.Writer, results []auditResult, detailed bool) error {
	if len(results) == 0 {
		_, err := fmt.Fprintln(w, "No installed skills.")
		return err
	}
	var b strings.Builder
	var block, warn, info int
	for _, r := range results {
		block, warn, info = block+r.Count(audit.Block), warn+r.Count(audit.Warn), info+r.Count(audit.Info)
		if !detailed && r.Count(audit.Block)+r.Count(audit.Warn) == 0 {
			continue
		}
		where := r.Scope
		if where != "" {
			where = " (" + where + ")"
		}
		fmt.Fprintf(&b, "%s%s  %s\n", audit.Printable(r.Name), where, audit.Printable(paths.Native(r.Path)))
		shown := map[[2]string]int{}
		for _, f := range r.Findings {
			if !detailed && f.Severity == audit.Info {
				continue
			}
			k := [2]string{f.Rule, f.File}
			if shown[k]++; shown[k] > 3 {
				continue
			}
			at := f.File
			if f.Line > 0 {
				at = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			fmt.Fprintf(&b, "  %-5s  %s  %s\n", f.Severity, f.Rule, at)
			if f.Excerpt != "" {
				fmt.Fprintf(&b, "         %s\n", f.Excerpt)
			}
			fmt.Fprintf(&b, "         %s\n", f.Why)
		}
		more := 0
		for _, n := range shown {
			more += max(0, n-3)
		}
		if more > 0 {
			fmt.Fprintf(&b, "  and %d more of the same kind (see --json)\n", more)
		}
		if detailed {
			for _, list := range []struct {
				title string
				items []string
			}{{"Scripts", r.Scripts}, {"Commands", r.Commands}, {"Hosts", r.Hosts}} {
				if n := len(list.items); n > 20 {
					fmt.Fprintf(&b, "  %s: %s, and %d more\n", list.title, strings.Join(list.items[:20], ", "), n-20)
				} else if n > 0 {
					fmt.Fprintf(&b, "  %s: %s\n", list.title, strings.Join(list.items, ", "))
				}
			}
		}
		b.WriteByte('\n')
	}
	if block+warn == 0 {
		fmt.Fprintf(&b, "%d skill(s) checked: no known warning signs.\n", len(results))
	} else {
		fmt.Fprintf(&b, "%d skill(s) checked: %d block, %d warn, %d info.\n", len(results), block, warn, info)
	}
	b.WriteString("This is a static check for known patterns; it cannot show that a skill is safe.\n")
	_, err := io.WriteString(w, b.String())
	return err
}
