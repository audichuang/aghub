package cli

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

func (a *app) doctorCmd() *cobra.Command {
	var verifyLinks, failOnIssues, network bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose installed skills: source, on-disk master, and lock health (read-only). Scope -g/-p/--all; default spans global + project",
		Args:  cobra.NoArgs,
		RunE: a.run(func(c *Context, _ []string) error {
			if network {
				return doctorNetwork(c)
			}
			return doctor(c, verifyLinks, failOnIssues)
		}),
	}
	f := cmd.Flags()
	f.BoolVar(&verifyLinks, "verify-links", false, "Verify each selected agent's skill referrer against the Master. Supports one id, a comma-separated roster, or `-a all`")
	f.BoolVar(&failOnIssues, "fail-on-issues", false, "Exit non-zero when any issue is found, so `doctor` can gate a script or a CI step. Opt-in: the default exit code is unchanged.\n\nCounts BOTH axes: an actionable `health` — `orphan-lock` (a lock entry with no master on disk), `invalid-skill` (a master whose SKILL.md does not parse) or `master-is-symlink` (the store must hold the skill's own bytes; `repair` refuses it, so replace it with a real directory by hand) — and, with `--verify-links`, any per-agent referrer problem.\n\nNot counted, because they are correct resting states: `untracked` (a master placed by hand, with no lock entry), `withheld` (not granted to that agent) and `unsupported` (the agent cannot hold a skill).")
	f.BoolVar(&network, "network", false, "Test the ways to fetch skills (GitHub API, git over https, ZIP and release downloads) and show the proxy in use, instead of checking skills. Changes nothing")
	return cmd
}

// readScopes is the stores a read-only diagnostic covers.
func readScopes(s Scope) []model.WriteScope {
	var out []model.WriteScope
	if s.Kind() != model.ProjectOnly {
		out = append(out, model.WriteScope{})
	}
	if s.Kind() != model.GlobalOnly && s.ProjectRoot() != "" {
		out = append(out, model.WriteScope{ProjectRoot: s.ProjectRoot()})
	}
	return out
}

func doctor(c *Context, verifyLinks, failOnIssues bool) error {
	var roster []model.AgentType
	if verifyLinks {
		if roster = c.Agents.List; c.Agents.All {
			roster = model.AllAgents
		}
	}
	rows := []skills.Row{}
	for _, scope := range readScopes(c.Scope) {
		report, err := skills.Report(scope, roster)
		if err != nil {
			return err
		}
		rows = append(rows, report...)
	}

	// Both axes: the health column and, when it ran, the link audit.
	axes := map[string]bool{}
	count := 0
	for _, r := range rows {
		if axis := r.IssueAxis(); axis != "" {
			axes[axis] = true
			count++
		}
	}
	gate := func() error {
		if !failOnIssues || count == 0 {
			return nil
		}
		what := "skill health issues"
		switch {
		case axes["both"] || axes["health"] && axes["links"]:
			what = "skill health and agent referrer issues"
		case axes["links"]:
			what = "agent referrer issues"
		}
		return fmt.Errorf("%d skill(s) with %s — see the report above", count, what)
	}

	if c.JSON {
		if err := output.JSON(c.Stdout, rows); err != nil {
			return err
		}
		c.NoteAnswerOnStdout()
		return gate()
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(c.Stdout, "No installed skills.")
		return err
	}
	table := [][]string{{"SCOPE", "SKILL", "SOURCE", "MASTER", "HEALTH", "LINKS"}}
	for _, r := range rows {
		table = append(table, []string{r.Scope, r.Skill, r.Source, string(r.Master), r.Health, r.LinkAudit.Label()})
	}
	if _, err := fmt.Fprintln(c.Stdout, output.Table(table)); err != nil {
		return err
	}
	doctorNotes(c, rows)
	if !verifyLinks { // its notes name the command
		c.hint(func() string { return linksHint(c) })
	}
	return gate()
}

// doctorNotes prints one hint per kind of fault, so the command a user copies
// fixes the state that produced it.
func doctorNotes(c *Context, rows []skills.Row) {
	note := func(format string, args ...any) { fmt.Fprintf(c.Stderr, "note: "+format+"\n", args...) }
	health := func(value string) (n int) {
		for _, r := range rows {
			if r.Health == value {
				n++
			}
		}
		return n
	}
	if n := health("orphan-lock"); n > 0 {
		note("%d orphan lock ent(y/ies) — run `aghub-cli prune-lock` to clear", n)
	}
	if n := health("untracked"); n > 0 {
		note("%d untracked skill(s) on disk with no lock — compare or back up local content, then delete "+
			"before reinstalling via source sync; sync never overwrites an existing Master", n)
	}

	// An unusable Master is one fault on one row: its agents' states are
	// symptoms, so the row joins no other bucket.
	type bucket struct {
		agents          int
		global, project bool
	}
	buckets := map[skills.Remedy]bucket{}
	unusableMasters := 0
	for _, r := range rows {
		unusable := r.Health == "master-is-symlink" ||
			slices.ContainsFunc(r.LinkAudit.Agents, func(a skills.AgentLink) bool { return a.State.Remedy() == skills.ReplaceMaster })
		if unusable {
			unusableMasters++
			continue
		}
		for _, a := range r.LinkAudit.Agents {
			b := buckets[a.State.Remedy()]
			b.agents++
			b.project = b.project || r.Scope == "project"
			b.global = b.global || r.Scope != "project"
			buckets[a.State.Remedy()] = b
		}
	}
	// The flag comes from the rows, never from the command's own scope.
	scopeFlag := func(b bucket) string {
		switch {
		case b.project && b.global:
			return "<-g|-p>"
		case b.project:
			return "-p"
		}
		return "-g"
	}

	if b := buckets[skills.LeftoverMaster]; b.agents > 0 {
		note("%d orphan master(s) — a master with no lock entry and no slot for this agent. There is no "+
			"source to relink from; remove the master directory if nothing reads it. Check the other agents' "+
			"rows first: an untracked master can still have a live `linked` referrer, and deleting it would "+
			"dangle that link.", b.agents)
	}
	if b := buckets[skills.Reinstall]; b.agents > 0 {
		note("%d agent referrer issue(s) — repair a missing or dangling link with:\n  aghub-cli %s -a <agent> "+
			"source sync <source> --skill <name> --install-missing --yes\n(<source> is the SOURCE column of "+
			"`aghub-cli source list`.) Foreign links and real-path conflicts are not repaired by sync — "+
			"inspect those.", b.agents, scopeFlag(b))
	}
	if b := buckets[skills.Relink]; b.agents > 0 {
		note("%d agent referrer(s) reaching the master through ANOTHER link (`chain`) — re-point them with:\n"+
			"  aghub-cli %s repair <name> --yes\n(`source sync --install-missing` cannot: the chain already "+
			"resolves to the master, so linking reports it as already linked and writes nothing.)",
			b.agents, scopeFlag(b))
	}
	if unusableMasters > 0 {
		note("%d skill(s) whose master is not a real directory — the store holds a link (or a file) where "+
			"the skill's own bytes must live. `aghub-cli repair` refuses it, naming this layout: replace the "+
			"entry under the `.aghub` store with a real directory yourself, then re-run.", unusableMasters)
	}
}
