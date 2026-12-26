package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"

	"github.com/audichuang/aghub/go/internal/model"
)

func applyUpdate(c *Context, cmd *cobra.Command, args []string) error {
	yes, _ := cmd.Flags().GetBool("yes")
	if outdated, _ := cmd.Flags().GetBool("outdated"); outdated {
		return applyOutdated(c, cmd, yes)
	}
	if !yes {
		return errors.New("refusing to overwrite skill files without --yes")
	}
	name := args[1]
	m, scan, err := writer(c)
	if err != nil {
		return err
	}
	row := updateDeps(c).ApplyLocked(consent(m, cmd), []string{name}, nil, scan)[0]
	if row.Err != nil {
		message, code := lockedResyncError(c, name, row.Err)
		return &model.Error{Code: code, Message: message}
	}
	if c.JSON {
		return output.JSON(c.Stdout, struct {
			Success     bool     `json:"success"`
			Name        string   `json:"name"`
			Scope       string   `json:"scope"`
			UpdatedHash string   `json:"updatedHash"`
			Paths       []string `json:"paths"`
			Error       *string  `json:"error"`
			// Set only when git's ZIP stood in for it.
			ZipBecause map[string]string `json:"zipBecause,omitempty"`
		}{true, name, c.Scope.Label(), row.Hash, row.Paths, nil, c.zipBecause()})
	}
	fmt.Fprintf(c.Stdout, "updated skill '%s' (%s scope)\n", name, c.Scope.Label())
	for _, path := range row.Paths {
		fmt.Fprintf(c.Stdout, "  %s\n", paths.Native(path))
	}
	_, err = fmt.Fprintf(c.Stdout, "hash: %s\n", row.Hash)
	return err
}

// lockedResyncError words why a locked skill was not refreshed.
func lockedResyncError(c *Context, name string, err error) (message, code string) {
	var fetch *update.FetchError
	var resync *skills.ResyncError
	var findings *skills.FindingsError
	switch {
	case errors.As(err, &findings):
		return findings.Error(), findings.Code()
	case errors.Is(err, update.ErrEntryNotFound):
		label := "global"
		if c.Scope.Kind() == model.ProjectOnly {
			label = "project"
		}
		return "skill '" + name + "' is not in " + label + " lock", "SKILL_LOCK_ENTRY_NOT_FOUND"
	case errors.Is(err, update.ErrMissingSkillPath), errors.Is(err, update.ErrInvalidSkillPath):
		return err.Error(), codeSkillPathNotFound
	case errors.Is(err, update.ErrSkillNotFound):
		return err.Error(), codeSkillPathNotFound
	case errors.Is(err, update.ErrAmbiguousHost):
		return "skill '" + name + "' was recorded without its host (a self-hosted GitLab?); reinstall it from the real URL", codeFetchFailed
	case errors.Is(err, update.ErrNotInstalled):
		return "skill '" + name + "' is locked but no installed copy was found", codeNotInstalled
	case errors.As(err, &fetch) && fetch.Auth:
		return "failed to fetch source repository: authentication failed", codeFetchFailed
	case errors.As(err, &fetch):
		return "failed to fetch source repository: " + git.RedactSourceCredentials(fetch.Detail), codeFetchFailed
	case errors.As(err, &resync):
		message, code = resyncRowError(name, err)
		return message, code
	}
	return err.Error(), model.CodeIO
}

func applyOutdated(c *Context, cmd *cobra.Command, yes bool) error {
	if scope, err := c.Scope.WriteScope(); yes && err == nil {
		skills.Recover(scope)
	}
	locks, err := readLocksChecked(c.Scope)
	if err != nil {
		return err
	}
	type renamed struct {
		Name    string `json:"name"`
		NewName string `json:"newName"`
	}
	type uncheckable struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	}
	type kept struct {
		Name      string `json:"name"`
		Overwrite string `json:"overwrite"` // the command that replaces the edits
		// Uncompared: why nobody can tell whether they are edits.
		Uncompared string `json:"uncompared,omitempty"`
	}
	report := struct {
		DryRun      bool          `json:"dryRun"`
		Scope       string        `json:"scope"`
		Skills      []string      `json:"skills"`
		Renamed     []renamed     `json:"renamed"`
		Uncheckable []uncheckable `json:"uncheckable"`
		Results     []any         `json:"results"`
		Kept        []kept        `json:"kept,omitempty"` // edited here, so not updated
		// Set only when git's ZIP stood in for it.
		ZipBecause map[string]string `json:"zipBecause,omitempty"`
	}{DryRun: !yes, Scope: c.Scope.Label(), Skills: []string{}, Renamed: []renamed{}, Uncheckable: []uncheckable{}, Results: []any{}}
	overwrite, _ := cmd.Flags().GetBool("overwrite-edits")
	m, scan, err := writer(c)
	if err != nil {
		return err
	}
	m = consent(m, cmd)
	keep := func(name, uncompared string) {
		report.Kept = append(report.Kept, kept{name, skills.OverwriteCommand(name, m.Scope), uncompared})
	}
	type failedRow struct {
		Name        string  `json:"name"`
		Success     bool    `json:"success"`
		UpdatedHash *string `json:"updatedHash"`
		Error       string  `json:"error"`
		Code        string  `json:"code"`
		Retryable   bool    `json:"retryable"`
		Findings    any     `json:"findings,omitempty"`
	}
	refuse := func(name string, err error) (message string) {
		message, code := lockedResyncError(c, name, err)
		var resync *skills.ResyncError
		report.Results = append(report.Results, failedRow{name, false, nil, message, code, errors.As(err, &resync) && resync.Retryable(), findingsOf(err)})
		return message
	}
	judged, refused := map[string]string{}, map[string]string{}
	deps := updateDeps(c)
	deps.ByHand.Flags = update.ImportFlags(yes, m)
	if !yes {
		var holders []skills.Holder
		deps.Preflight = func(r update.Result, dir string) error {
			if holders == nil {
				holders = scan()
			}
			return m.PreflightUpdate(r.Name, dir, r.Edited, holders)
		}
	}
	views := checkViews(c, deps, locks, true)
	full := 0
	for _, view := range views {
		switch {
		case view.Edited && !overwrite && !yes && view.refused == nil:
			keep(view.Name, view.Uncompared)
		case view.Status == update.StatusUpdateAvailable, view.stale:
			report.Skills = append(report.Skills, view.Name)
			if view.refused != nil {
				refused[view.Name] = refuse(view.Name, view.refused)
			}
			if view.judged != "" {
				judged[view.Name] = view.judged
			}
		case view.Status == update.StatusRenamed:
			report.Renamed = append(report.Renamed, renamed{view.Name, *view.NewName})
		case view.Status == update.StatusUncheckable:
			if *view.Reason == update.ReasonDiskFull {
				full++
			}
			report.Uncheckable = append(report.Uncheckable, uncheckable{view.Name, *view.Reason})
		}
	}
	notes := func() {
		for _, k := range report.Kept {
			fmt.Fprint(c.Stdout, "kept: "+keptLine(k.Name, k.Uncompared, k.Overwrite))
		}
		for _, r := range report.Renamed {
			fmt.Fprintf(c.Stdout, "skipped: %s was renamed upstream to '%s' — run `aghub-cli source accept-rename %s %s`\n",
				r.Name, r.NewName, r.Name, r.NewName)
		}
		for _, u := range report.Uncheckable {
			fmt.Fprintf(c.Stdout, "could not check: %s (%s)\n", u.Name, u.Reason)
		}
	}
	scope := c.Scope.Label()
	// Rust answers "network" and exits 0.
	finish := func() error {
		if len(refused) > 0 {
			c.NoteAnswerOnStdout()
			return fmt.Errorf("%d skill update(s) would fail (see the preview above)", len(refused))
		}
		if full == 0 {
			return nil
		}
		c.NoteAnswerOnStdout()
		return fmt.Errorf("could not check %d skill(s): the disk is full", full)
	}

	if !yes || len(report.Skills) == 0 {
		if c.JSON {
			report.ZipBecause = c.zipBecause()
			if err := output.JSON(c.Stdout, report); err != nil {
				return err
			}
			return finish()
		}
		switch {
		case len(report.Skills) > 0:
			fmt.Fprintf(c.Stdout, "%d skill(s) can be updated (%s scope; pass --yes to apply — this OVERWRITES local edits to them if you add --overwrite-edits, and keeps edited skills otherwise):\n",
				len(report.Skills), scope)
			for _, name := range report.Skills {
				if message, ok := refused[name]; ok {
					fmt.Fprintf(c.Stdout, "  would update — refused: %s — %s\n", name, message)
				} else {
					fmt.Fprintf(c.Stdout, "  would update: %s\n", name)
				}
			}
		case len(report.Kept) > 0:
			fmt.Fprintf(c.Stdout, "No skill to update (%s scope) but the ones you edited:\n", scope)
		case len(report.Renamed) == 0 && len(report.Uncheckable) == 0:
			fmt.Fprintf(c.Stdout, "Nothing to update (%s scope).\n", scope)
		default:
			fmt.Fprintf(c.Stdout, "No update candidates confirmed (%s scope).\n", scope)
		}
		notes()
		return finish()
	}

	// Each row is pinned to the commit the check judged: a tip that moved since
	// is refused rather than installed unseen.
	rows := updateDeps(c).ApplyLocked(m, report.Skills, judged, scan)
	failed := 0
	for _, row := range rows {
		if why, kept := keptEdits(row.Err); kept {
			keep(row.Name, why)
			report.Skills = slices.DeleteFunc(report.Skills, func(name string) bool { return name == row.Name })
			continue
		}
		if row.Err == nil {
			report.Results = append(report.Results, struct {
				Name        string  `json:"name"`
				Success     bool    `json:"success"`
				UpdatedHash string  `json:"updatedHash"`
				Error       *string `json:"error"`
				Code        *string `json:"code"`
			}{row.Name, true, row.Hash, nil, nil})
			if !c.JSON {
				fmt.Fprintf(c.Stdout, "updated: %s\n", row.Name)
			}
			continue
		}
		failed++
		message := refuse(row.Name, row.Err)
		if !c.JSON {
			fmt.Fprintf(c.Stdout, "failed: %s — %s\n", row.Name, message)
		}
	}
	if c.JSON {
		report.ZipBecause = c.zipBecause()
		if err := output.JSON(c.Stdout, report); err != nil {
			return err
		}
	} else {
		also := ""
		if n := len(report.Kept); n > 0 {
			also = fmt.Sprintf(", %d kept", n)
		}
		fmt.Fprintf(c.Stdout, "%d updated, %d failed%s (%s scope)\n", len(rows)-failed-len(report.Kept), failed, also, scope)
		notes()
	}
	if failed > 0 {
		c.NoteAnswerOnStdout()
		return fmt.Errorf("%d skill update(s) failed (see the results above)", failed)
	}
	return finish()
}
