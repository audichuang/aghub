package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

// writer is what a fetched-content write needs, and the scan of what every
// managed agent holds, which it repeats under the mutation lock.
func writer(c *Context) (skills.Mutation, func() []skills.Holder, error) {
	scope, err := c.Scope.WriteScope()
	if err != nil {
		return skills.Mutation{}, nil, err
	}
	log := c.Log()
	probe := func(agent model.AgentType) {
		if c.Verbose {
			logAvailability(c, agents.Get(agent))
		}
	}
	scan := func() []skills.Holder {
		var out []skills.Holder
		for _, a := range load.Managed(c.Scope.Kind(), scope.ProjectRoot, log) {
			out = append(out, skills.Holder{Agent: a.Agent, Skills: a.Skills})
		}
		return out
	}
	return skills.Mutation{Scope: scope, Log: log, Probe: probe}, scan, nil
}

type syncOptions struct {
	source              string
	ref                 *string
	update, install, do bool
	names               []string
	archive             *string // a downloaded ZIP to read instead of fetching
	consent             func(skills.Mutation) skills.Mutation
}

func syncRun(c *Context, cmd *cobra.Command, source string) error {
	flags := cmd.Flags()
	o := syncOptions{source: strings.TrimSpace(source), ref: flagValue(cmd, "ref"), archive: flagValue(cmd, "archive"),
		consent: func(m skills.Mutation) skills.Mutation { return consent(m, cmd) }}
	o.update, _ = flags.GetBool("update")
	o.install, _ = flags.GetBool("install-missing")
	o.do, _ = flags.GetBool("yes")
	// GetStringArray reads a lone empty value back as no value.
	for _, value := range flags.Lookup("skill").Value.(pflag.SliceValue).GetSlice() {
		o.names = append(o.names, strings.Split(value, ",")...)
	}
	if universal, _ := flags.GetBool("universal"); universal {
		fmt.Fprintln(c.Stderr, "warning: --universal is deprecated and ignored; skill installs are always symlink-only (.aghub master + per-agent link)")
	}
	return syncSource(c, o)
}

type agentResultView struct {
	Agent     string  `json:"agent"`
	Installed bool    `json:"installed"`
	Error     *string `json:"error,omitempty"`
}

type syncActionView struct {
	Action    string            `json:"action"` // "install" or "update"
	Name      string            `json:"name"`
	SkillPath string            `json:"skillPath"`
	Applied   bool              `json:"applied"`
	Error     *string           `json:"error,omitempty"`
	ErrorCode string            `json:"errorCode,omitempty"`
	Agents    []agentResultView `json:"agents,omitempty"`
	Findings  any               `json:"findings,omitempty"`
	// Edited: the user edited it, so it is kept; Overwrite is the command that
	// replaces the edits.
	Edited bool `json:"edited,omitempty"`
	// Uncompared: why nobody can tell whether they are edits.
	Uncompared string `json:"uncompared,omitempty"`
	Overwrite  string `json:"overwrite,omitempty"`
}

func (a syncActionView) failed() bool {
	return a.Error != nil || slices.ContainsFunc(a.Agents, func(r agentResultView) bool { return r.Error != nil })
}

type syncOutcomeView struct {
	Source       string            `json:"source"`
	Scope        string            `json:"scope"`
	DryRun       bool              `json:"dryRun"`
	TargetAgents []model.AgentType `json:"targetAgents,omitempty"`
	Actions      []syncActionView  `json:"actions"`
	ZipBecause   map[string]string `json:"zipBecause,omitempty"`
}

type planRow struct {
	action string
	row    update.SkillDiff
}

const pathNotInSource = "skillPath was not found in the source"

// narrowByName keeps the requested rows in source order and reports the
// requested names no row has.
func narrowByName(rows []update.SkillDiff, names []string) (kept []update.SkillDiff, unknown []string) {
	present := map[string]bool{}
	for _, r := range rows {
		present[r.Name] = true
		if slices.Contains(names, r.Name) {
			kept = append(kept, r)
		}
	}
	for _, name := range names {
		if !present[name] {
			unknown = append(unknown, name)
		}
	}
	return kept, unknown
}

// syncTargets is the agents an install links. "all" leaves out the agents that
// cannot hold a skill here and the ones the user turned off.
func syncTargets(c *Context, scope model.WriteScope) []model.AgentType {
	if !c.Agents.All {
		return c.Agents.List
	}
	disabled, _, err := settings.ReadDisabled()
	if err != nil {
		c.Log().Warnf("ignoring unreadable agent settings in %q: %v", paths.Native(paths.AppDataDir()), err)
	}
	var out []model.AgentType
	for _, d := range agents.All {
		if !slices.Contains(disabled, d.ID) && d.SkillWritePath(scope.ProjectRoot, c.Scope.Kind()) != "" {
			out = append(out, d.ID)
		}
	}
	return out
}

func syncSource(c *Context, o syncOptions) error {
	if o.do && !o.update && !o.install {
		return errors.New("--yes needs an action: pass --install-missing (install missing skills) and/or --update " +
			"(refresh outdated ones). Without either, `source sync` only prints an overview.")
	}
	m, scan, err := writer(c)
	if err != nil {
		return err
	}
	m = o.consent(m)
	if o.do {
		skills.Recover(m.Scope)
	}
	shown := git.RedactSourceCredentials(o.source)
	deps := updateDeps(c)
	deps.ByHand.Action, deps.ByHand.Flags = update.ImportAction(o.install, o.update, o.names), update.ImportFlags(o.do, m)
	if o.archive != nil {
		deps = deps.FromArchive(*o.archive, false)
	}
	plan, err := deps.PlanSync(o.source, m.Scope, o.ref)
	var multiple *update.MultipleRefs
	if errors.As(err, &multiple) {
		names := make([]string, len(multiple.Refs))
		for i, ref := range multiple.Refs {
			names[i] = "(default branch)"
			if ref != nil {
				names[i] = *ref
			}
		}
		return fmt.Errorf("source '%s' has skills pinned to %d different refs:\n  %s\nRun it again with --ref to work on one of them.",
			shown, len(names), strings.Join(names, "\n  "))
	}
	if err != nil {
		return refusalError(o.source, err)
	}
	defer plan.Tree.Remove()
	if o.archive != nil {
		warnAboutArchive(c, o, plan, m.Scope)
	}

	rows := plan.Rows
	if len(o.names) > 0 {
		kept, unknown := narrowByName(rows, o.names)
		if len(unknown) > 0 {
			available := make([]string, len(rows))
			for i, r := range rows {
				available[i] = r.Name
			}
			fmt.Fprintf(c.Stderr, "warning: source '%s' has no skill named: %s (available: %s)\n",
				shown, strings.Join(unknown, ", "), strings.Join(available, ", "))
		}
		rows = kept
	}
	if !o.update && !o.install {
		return printNoActionPlan(c, o.source, rows)
	}

	targets := syncTargets(c, m.Scope)
	if len(targets) == 0 {
		return errors.New("no agent in the current scope can receive skills — nothing to install")
	}

	// A named skill is also re-linked when already installed, or when only its
	// lock entry is left: the install is idempotent and refuses other content.
	var actions []planRow
	if o.install {
		named := len(o.names) > 0
		for _, r := range rows {
			if r.State == update.StateNotInstalled || named && (r.State == update.StateInstalledCurrent ||
				r.State == update.StateUncheckable && r.Reason == update.ReasonLocal) {
				actions = append(actions, planRow{"install", r})
			}
		}
	}
	if o.update {
		for _, r := range rows {
			// A killed update may have left only the lock behind.
			if r.State == update.StateInstalledOutdated || r.LockStale {
				actions = append(actions, planRow{"update", r})
			}
		}
	}

	// An unresolvable source is refused before the preview, as before a write.
	if _, err := plan.Fetched(update.SkillDiff{}); err != nil {
		return err
	}
	installs := slices.ContainsFunc(actions, func(a planRow) bool { return a.action == "install" })
	view := syncOutcomeView{Source: o.source, Scope: c.Scope.Label(), DryRun: !o.do, Actions: []syncActionView{},
		ZipBecause: c.zipBecause()}
	if installs {
		view.TargetAgents = targets
	}
	if !o.do {
		return printSyncPreview(c, m, plan, actions, view, scan, len(o.names) == 1)
	}

	if installs {
		if err := batch.SkillPreflight(targets, c.Scope.Kind()); err != nil {
			return err
		}
	}
	for _, a := range actions {
		row := syncActionView{Action: a.action, Name: a.row.Name, SkillPath: a.row.SkillPath}
		if a.action == "install" {
			applyInstall(m, plan, a.row, targets, &row)
		} else {
			applySyncUpdate(deps, m, plan, a.row, scan, &row, len(o.names) == 1)
		}
		view.Actions = append(view.Actions, row)
	}
	if c.JSON {
		if err := output.JSON(c.Stdout, view); err != nil {
			return err
		}
	} else {
		printSyncResults(c, view.Actions)
	}
	if slices.ContainsFunc(view.Actions, syncActionView.failed) {
		c.NoteAnswerOnStdout()
		return errors.New("one or more sync actions failed (see the results above)")
	}
	return nil
}

// warnAboutArchive says what a ZIP cannot tell, or tells that looks wrong.
func warnAboutArchive(c *Context, o syncOptions, plan *update.Plan, scope model.WriteScope) {
	warn := func(format string, args ...any) { fmt.Fprintf(c.Stderr, "warning: "+format+"\n", args...) }
	commit := plan.Tree.Snapshot.CommitOID
	if update.CommitInstalled(o.source, commit, scope) {
		warn("the ZIP holds commit %s, which is already installed", commit)
	}
	switch suffix := git.ZipSuffix(*o.archive, plan.Source); {
	case plan.Ref != nil, suffix == "", strings.EqualFold(suffix, commit):
	default:
		warn("the ZIP looks like a download of '%s' (or of another repository), but the lock will record the default branch; "+
			"pass --ref <branch or tag> if that is not what you downloaded", suffix)
	}
	warn("a ZIP does not show which files the repository's .gitattributes left out of downloads, and check cannot tell later; " +
		"if a skill lacks a file, reinstall it where git or the GitHub API is reachable")
}

func applyInstall(m skills.Mutation, plan *update.Plan, d update.SkillDiff, targets []model.AgentType, row *syncActionView) {
	wanted, err := plan.Fetched(d)
	if err == nil && wanted.SkillFile == "" {
		err = errors.New(pathNotInSource)
	}
	var report skills.FetchedReport
	if err == nil {
		report, err = m.InstallFetched(wanted, targets)
	}
	if err != nil {
		message := err.Error()
		row.Error, row.Findings = &message, findingsOf(err)
		if refused := (*skills.FindingsError)(nil); errors.As(err, &refused) {
			row.ErrorCode = refused.Code()
		}
		return
	}
	for _, r := range report.Results {
		view := agentResultView{Agent: string(r.Agent), Installed: r.Installed}
		if r.Error != "" {
			view.Error = &r.Error
			if row.Error == nil {
				row.Error = &r.Error
			}
		}
		row.Applied = row.Applied || r.Installed
		row.Agents = append(row.Agents, view)
	}
}

// applySyncUpdate refreshes one skill. One the user edited is kept, which only
// fails a run that names nothing else.
func applySyncUpdate(deps update.Deps, m skills.Mutation, plan *update.Plan, d update.SkillDiff, scan func() []skills.Holder, row *syncActionView, alone bool) {
	var expected *update.Coordinates
	if before, ok := plan.Before[d.Name]; ok {
		expected = &before
	}
	swapped, _, err := deps.ResyncFetched(m, plan.Tree, d.Name, plan.Source, d.SkillPath, expected, scan)
	if err == nil {
		row.Applied = len(swapped) > 0
		return
	}
	if why, kept := keptEdits(err); kept && !alone {
		row.Edited, row.Uncompared, row.Overwrite = true, why, skills.OverwriteCommand(d.Name, m.Scope)
		return
	}
	message, code := resyncRowError(d.Name, err)
	row.Error, row.ErrorCode, row.Findings = &message, code, findingsOf(err)
}

// resyncRowError words one failed update row of a sync.
func resyncRowError(name string, err error) (message, code string) {
	switch {
	case errors.Is(err, update.ErrInvalidSkillPath):
		return "locked skillPath was not found in source", codeSkillPathNotFound
	case errors.Is(err, update.ErrSourceAppeared):
		return err.Error(), skills.CodeSourceChanged
	case errors.Is(err, update.ErrSourceMismatch):
		return "the fetched source or skill path does not match what '" + name + "' is locked to; nothing was written", "SKILL_SOURCE_MISMATCH"
	}
	var findings *skills.FindingsError
	if errors.As(err, &findings) {
		return findings.Error(), findings.Code()
	}
	var resync *skills.ResyncError
	if !errors.As(err, &resync) {
		return err.Error(), model.CodeIO
	}
	switch resync.Code {
	case codeNotInstalled:
		return "skill '" + name + "' is locked but no installed copy was found", resync.Code
	case skills.CodeRenamedInSource:
		return skills.RenamedMessage(name, resync.NewName), resync.Code
	}
	return resync.Message, resync.Code
}

const (
	codeSkillPathNotFound = "SKILL_PATH_NOT_FOUND"
	codeNotInstalled      = "SKILL_NOT_INSTALLED"
)

func printSyncResults(c *Context, actions []syncActionView) {
	for _, a := range actions {
		if len(a.Agents) > 1 {
			var linked, already, failed int
			for _, r := range a.Agents {
				switch {
				case r.Installed:
					linked++
				case r.Error == nil:
					already++
				}
				if r.Error != nil {
					failed++
				}
			}
			fmt.Fprintf(c.Stdout, "%s: %s (%s) — %d installed, %d already present, %d failed\n",
				a.Action, a.Name, a.SkillPath, linked, already, failed)
			for _, r := range a.Agents {
				status := "already present"
				switch {
				case r.Error != nil:
					status = "failed: " + *r.Error
				case r.Installed:
					status = "installed"
				}
				fmt.Fprintf(c.Stdout, "    - %s: %s\n", r.Agent, status)
			}
			continue
		}
		switch {
		case a.Edited:
			fmt.Fprint(c.Stdout, "kept: "+keptLine(a.Name, a.Uncompared, a.Overwrite))
		case a.Error != nil:
			fmt.Fprintf(c.Stdout, "%s: %s — failed: %s\n", a.Action, a.Name, *a.Error)
		case a.Applied:
			fmt.Fprintf(c.Stdout, "%s: %s (%s)\n", a.Action, a.Name, a.SkillPath)
		default:
			fmt.Fprintf(c.Stdout, "%s: %s (%s) — skipped (already present)\n", a.Action, a.Name, a.SkillPath)
		}
	}
	if len(actions) == 0 {
		fmt.Fprintln(c.Stdout, "Nothing to do.")
	}
}

func printSyncPreview(c *Context, m skills.Mutation, plan *update.Plan, actions []planRow, view syncOutcomeView, scan func() []skills.Holder, alone bool) error {
	// The refusal --yes would give each row, from the same guard. Advisory:
	// nothing is locked, and the write checks again.
	refused := false
	var holders []skills.Holder
	for _, a := range actions {
		row := syncActionView{Action: a.action, Name: a.row.Name, SkillPath: a.row.SkillPath}
		if a.action == "install" {
			wanted, err := plan.Fetched(a.row)
			switch {
			case err != nil:
			case wanted.SkillFile == "":
				err = errors.New(pathNotInSource)
			default:
				err = m.PreflightFetched(wanted)
			}
			if err != nil {
				message := err.Error()
				row.Error, row.Findings, refused = &message, findingsOf(err), true
			}
		} else {
			if wanted, err := plan.Fetched(a.row); err == nil && wanted.SkillFile != "" {
				if holders == nil {
					holders = scan()
				}
				if err := m.PreflightUpdate(a.row.Name, paths.Parent(wanted.SkillFile), a.row.Edited, holders); err != nil {
					message, code := resyncRowError(a.row.Name, err)
					row.Error, row.ErrorCode, row.Findings, refused = &message, code, findingsOf(err), true
				}
			}
			if row.Error == nil && a.row.Edited && !m.OverwriteEdits {
				row.Edited, row.Uncompared, row.Overwrite = true, a.row.Uncompared, skills.OverwriteCommand(a.row.Name, m.Scope)
				refused = refused || alone
			}
		}
		view.Actions = append(view.Actions, row)
	}
	switch {
	case c.JSON:
		if err := output.JSON(c.Stdout, view); err != nil {
			return err
		}
	case len(actions) == 0:
		fmt.Fprintln(c.Stdout, "Nothing to do (everything is already in sync).")
		return nil
	default:
		fmt.Fprintln(c.Stdout, "Dry-run (pass --yes to apply):")
		if slices.ContainsFunc(actions, func(a planRow) bool { return a.action == "update" }) {
			fmt.Fprintln(c.Stdout, "  update target: scoped Master + existing referrers (`-a/--agent` applies only to install/relink actions)")
		}
		if len(view.TargetAgents) > 0 {
			names := make([]string, len(view.TargetAgents))
			for i, id := range view.TargetAgents {
				names[i] = string(id)
			}
			fmt.Fprintf(c.Stdout, "  target agents (%d): %s\n", len(names), strings.Join(names, ", "))
		}
		for _, a := range view.Actions {
			if a.Edited {
				fmt.Fprint(c.Stdout, "  would keep: "+keptLine(a.Name, a.Uncompared, a.Overwrite))
			} else if a.Error == nil {
				fmt.Fprintf(c.Stdout, "  would %s: %s (%s)\n", a.Action, a.Name, a.SkillPath)
			} else {
				fmt.Fprintf(c.Stdout, "  would %s — refused: %s — %s\n", a.Action, a.Name, *a.Error)
			}
		}
	}
	if refused {
		c.NoteAnswerOnStdout()
		return errors.New("one or more sync actions would fail (see the preview above)")
	}
	return nil
}

func printNoActionPlan(c *Context, source string, rows []update.SkillDiff) error {
	var counts struct {
		NotInstalled      int `json:"notInstalled"`
		InstalledOutdated int `json:"installedOutdated"`
		InstalledCurrent  int `json:"installedCurrent"`
		Deprecated        int `json:"deprecated"`
		Other             int `json:"other"`
	}
	for _, r := range rows {
		switch r.State {
		case update.StateNotInstalled:
			counts.NotInstalled++
		case update.StateInstalledOutdated:
			counts.InstalledOutdated++
		case update.StateInstalledCurrent:
			counts.InstalledCurrent++
		case update.StateDeprecated:
			counts.Deprecated++
		default:
			counts.Other++
		}
	}
	if c.JSON {
		view := struct {
			Source         string            `json:"source"`
			Scope          string            `json:"scope"`
			ActionSelected bool              `json:"actionSelected"`
			Counts         any               `json:"counts"`
			Skills         []diffSkillView   `json:"skills"`
			ZipBecause     map[string]string `json:"zipBecause,omitempty"`
		}{Source: source, Scope: c.Scope.Label(), Counts: counts, Skills: []diffSkillView{}, ZipBecause: c.zipBecause()}
		for _, r := range rows {
			view.Skills = append(view.Skills, diffRow(r))
		}
		return output.JSON(c.Stdout, view)
	}
	table := [][]string{{"STATE", "NAME", "SKILL_PATH"}}
	var kept keptNotes
	for _, r := range rows {
		kept.add(r.Name, r.Edited, r.Uncompared)
		table = append(table, []string{r.State, r.Name, r.SkillPath})
	}
	fmt.Fprintln(c.Stdout, output.Table(table))
	fmt.Fprint(c.Stdout, kept)
	fmt.Fprintf(c.Stdout, "No action selected. Pass --install-missing to install the %d not-installed skill(s) and/or --update to update the %d outdated skill(s).\n",
		counts.NotInstalled, counts.InstalledOutdated)
	return nil
}

func acceptRename(c *Context, cmd *cobra.Command, old, renamed string) error {
	m, scan, err := writer(c)
	if err != nil {
		return err
	}
	m = consent(m, cmd)
	ref := flagValue(cmd, "ref")
	yes, _ := cmd.Flags().GetBool("yes")
	if !yes {
		if err := updateDeps(c).PreviewRename(m, old, renamed, ref, scan); err != nil {
			return renameError(renamed, err)
		}
		if c.JSON {
			return output.JSON(c.Stdout, struct {
				Success bool   `json:"success"`
				DryRun  bool   `json:"dryRun"`
				Applied bool   `json:"applied"`
				OldName string `json:"oldName"`
				NewName string `json:"newName"`
				Scope   string `json:"scope"`
			}{true, true, false, old, renamed, c.Scope.Label()})
		}
		_, err := fmt.Fprintf(c.Stdout, "Dry-run: would install '%s' and remove '%s' (%s). Pass --yes to execute.\n",
			renamed, old, c.Scope.Label())
		return err
	}
	hash, installed, err := updateDeps(c).Rename(m, old, renamed, ref, scan)
	if err != nil {
		return renameError(renamed, err)
	}
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			Success       bool     `json:"success"`
			DryRun        bool     `json:"dryRun"`
			Applied       bool     `json:"applied"`
			OldName       string   `json:"oldName"`
			NewName       string   `json:"newName"`
			Scope         string   `json:"scope"`
			InstalledHash string   `json:"installedHash"`
			Paths         []string `json:"paths"`
		}{true, false, true, old, renamed, c.Scope.Label(), hash, installed})
	}
	_, err = fmt.Fprintf(c.Stdout, "Renamed '%s' → '%s': installed to %d path(s), removed old skill.\n", old, renamed, len(installed))
	return err
}

const (
	needsCredential = "This source needs a credential. Log in with git (e.g. `gh auth login`), or set GIT_PASSWORD (any host) " +
		"or GITHUB_TOKEN (github.com) in the environment, and retry."
	codeFetchFailed = "SOURCE_FETCH_FAILED"
)

func renameError(renamed string, err error) error {
	coded := func(code, message string) error {
		if code == "" {
			return errors.New(message)
		}
		return &model.Error{Code: code, Message: message}
	}
	var fetch *update.FetchError
	var refused *skills.RenameError
	switch {
	case errors.As(err, &fetch) && fetch.Auth:
		return coded(codeFetchFailed, needsCredential)
	case errors.As(err, &fetch):
		return coded(codeFetchFailed, "Failed to fetch source repository: "+update.RedactedDetail(fetch))
	case errors.Is(err, update.ErrCatalogScan):
		return coded(codeSkillPathNotFound, err.Error())
	case errors.Is(err, update.ErrNewNotFound):
		return coded(codeSkillPathNotFound, "new skill '"+renamed+"' was not found in the fetched source")
	case errors.As(err, &refused):
		return coded(refused.Code, refused.Message)
	}
	return err
}
