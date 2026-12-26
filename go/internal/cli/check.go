package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/update"
)

// defaultResult is --write-result without a PATH. No path can hold a NUL.
const defaultResult = "\x00"

func (a *app) checkCmd() *cobra.Command {
	var online bool
	var result string
	cmd := &cobra.Command{
		Use:   "check <RESOURCE>",
		Short: "Check installed skills for available updates",
		Long:  "Scope defaults to BOTH global and the current project, like the other diagnostics (`doctor`, `source list`, `source diff`); `-g` / `-p` still narrow it.\n\nOffline by default: remote sources report `uncheckable`/`network` with `checked: false`. Pass `--online` for a real update check.",
		Args:  resourceArgs(0, skillsOnly),
		RunE: a.run(func(c *Context, _ []string) error {
			return runCheck(c, online, result)
		}),
	}
	f := cmd.Flags()
	f.BoolVar(&online, "online", false, "Check upstream over the network: a tip preflight that downloads no objects, then a treeless fetch only when the tip moved. Default is offline (remote sources are reported `uncheckable`). Records the fetched tip as `refCommit` on global skills found up to date, so the next check can skip the fetch; offline and the project lock are never written")
	aliasFlag(cmd, "check-remote", "online")
	annotate(cmd, "online", visibleAlias, "check-remote")
	f.Var(checked{one: &result, check: nonEmpty}, "write-result", "Write a sidecar JSON summary (started/finished, counts, per-skill views). The sidecar never targets a lock or managed skill content. Omit PATH to use `$AGHUB_DATA_DIR/skill-check-last.json` (or the platform app data dir)")
	// Rust rejects the bare flag its own help offers (issue #116).
	f.Lookup("write-result").NoOptDefVal = defaultResult
	valued(cmd, "write-result", "[<PATH>]")
	argHelp(cmd, "<RESOURCE>", "Skills only", "skills")
	return cmd
}

// checkView is one row, in the HTTP API's wire shape.
type checkView struct {
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	Checked   bool    `json:"checked"` // false: nothing upstream was looked at
	Status    string  `json:"status"`
	Current   *string `json:"current,omitempty"`
	Available *string `json:"available,omitempty"`
	NewName   *string `json:"newName,omitempty"`
	Reason    *string `json:"reason,omitempty"`
	Edited    bool    `json:"edited,omitempty"` // an update would replace the user's edits
	// Uncompared: why nobody can tell whether they are edits.
	Uncompared string `json:"uncompared,omitempty"`
	// ZipBecause is git's reason when the source came as a ZIP instead.
	ZipBecause string `json:"zipBecause,omitempty"`
	// judged is the commit the row was judged against, for apply-update.
	judged string
	// stale: only the lock is behind, for apply-update.
	stale bool
	// refused is why a preview's update would not be written.
	refused error
}

type checkSidecar struct {
	StartedAt       string      `json:"startedAt"`
	FinishedAt      string      `json:"finishedAt"`
	Online          bool        `json:"online"`
	Scope           string      `json:"scope"`
	Results         []checkView `json:"results"`
	Failed          int         `json:"failed"`    // tried online, not finished
	NeedsAuth       int         `json:"needsAuth"` // wanted credentials it had not
	Skipped         int         `json:"skipped"`   // nothing could have answered
	UpdateAvailable int         `json:"updateAvailable"`
}

// lockedWriter lets goroutines share a writer.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// repoName is how a source is named to the user: owner/repo for GitHub, else
// the URL, never with a credential.
func repoName(url string) string {
	return strings.TrimPrefix(git.RedactURLUserinfo(strings.TrimSuffix(url, ".git")), "https://github.com/")
}

// zipBecause is git's reason by source for what came as a ZIP, nil for none:
// the "zipBecause" of the --json answers.
func (c *Context) zipBecause() map[string]string {
	var out map[string]string
	c.app.zipped.Range(func(source, reason any) bool {
		if out == nil {
			out = map[string]string{}
		}
		out[source.(string)] = reason.(string)
		return true
	})
	return out
}

// updateDeps wires the update package to this run: environment tokens, the
// cache under the app data root, and stderr.
func updateDeps(c *Context) update.Deps {
	log := c.Log()
	log.W = &lockedWriter{w: log.W}
	c.app.stopOnSignal()
	if c.app.repositories == nil {
		c.app.repositories = update.Repositories(paths.Join(paths.AppDataDir(), "cache"), log)
	}
	deps := update.Deps{
		Token: sourceToken,
		NewRepository: func() *update.Repository {
			r := c.app.repositories()
			r.Observe = c.blockedHint
			// One line per source, however often and from wherever it is fetched.
			r.Broke = func(url, reason string) {
				if _, said := c.app.zipped.LoadOrStore(repoName(url), reason); !said {
					fmt.Fprintf(log.W, "note: fetched %s as a ZIP, because git did not get through: %s\n", repoName(url), reason)
				}
			}
			return r
		},
		Log: log,
	}
	switch c.Scope.Kind() {
	case model.GlobalOnly:
		deps.ByHand.Global = "-g"
	case model.ProjectOnly:
		deps.ByHand.Global = "-p"
	}
	// Whom an install is for; an update is for whoever has the skill.
	if c.Path == "source sync" && c.app.agent != "claude" {
		deps.ByHand.Global += " -a " + c.app.agent
	}
	return deps
}

type lockSnapshot struct {
	global  *lock.GlobalFile // nil: scope not asked for
	project *lock.LocalFile
}

// readLocksChecked reads the locks a command is about to report on, once and
// failing closed: read fail-open, a broken lock would say nothing is installed.
func readLocksChecked(scope Scope) (locks lockSnapshot, err error) {
	if scope.Kind() != model.ProjectOnly {
		locks.global, err = lock.ReadGlobalChecked()
	}
	if err == nil && scope.Kind() != model.GlobalOnly && scope.ProjectRoot() != "" {
		locks.project, err = lock.ReadLocalChecked(scope.ProjectRoot())
	}
	if err != nil {
		// An IO error, so it prints with its cause under "Caused by:".
		err = &model.Error{Code: model.CodeIO, Message: "IO error: " + err.Error()}
	}
	return locks, err
}

func runCheck(c *Context, online bool, result string) error {
	locks, err := readLocksChecked(c.Scope)
	if err != nil {
		return err
	}
	started := lock.Now()
	views := checkViews(c, updateDeps(c), locks, online)
	c.hint(func() string { return updatesHint(views) })
	if err := printChecks(c, views, online); err != nil {
		return err
	}
	if result == "" {
		return nil
	}
	if err := git.Stopped(); err != nil { // the views say "network" for what was cut off
		return err
	}
	path := result
	if path == defaultResult {
		path = paths.Join(paths.AppDataDir(), "skill-check-last.json")
	}
	if err := writeSidecar(path, c.Scope, started, online, views); err != nil {
		// stdout already carries the answer; no second JSON document.
		if c.JSON {
			c.NoteAnswerOnStdout()
		}
		return err
	}
	return nil
}

// checkViews judges the locked skills, and on an online run records the fetched
// tips so the next one can skip the fetch.
func checkViews(c *Context, deps update.Deps, locks lockSnapshot, online bool) []checkView {
	var entries []update.Entry
	var identities update.Identities
	if locks.global != nil {
		entries, identities = deps.GlobalEntries(!online, locks.global)
	}
	if locks.project != nil {
		entries = append(entries, deps.ProjectEntries(!online, c.Scope.ProjectRoot(), locks.project)...)
	}
	mode := "offline"
	if online {
		mode = "online"
	}
	deps.Log.Debugf("Checking %d locked skill(s) (%s)", len(entries), mode)
	results := deps.Check(entries, !online)
	if online {
		// A busy lock must not discard the computed results.
		if err := update.HealRefCommits(results, identities); err != nil {
			deps.Log.Warnf("could not record check results in the skill lock: %v", err)
		}
	}
	slices.SortStableFunc(results, func(a, b update.Result) int {
		return cmp.Or(strings.Compare(a.Scope, b.Scope), strings.Compare(a.Name, b.Name))
	})
	views := make([]checkView, len(results))
	for i, r := range results {
		view := checkView{Name: r.Name, Scope: r.Scope, Checked: online, Status: r.Status, judged: r.JudgedCommit, stale: r.LockStale, Edited: r.Edited, Uncompared: r.Uncompared, refused: r.Refused}
		switch r.Status {
		case update.StatusUpdateAvailable:
			view.Current, view.Available = &r.Current, &r.Available
		case update.StatusRenamed:
			view.NewName = &r.NewName
		case update.StatusUncheckable:
			view.Reason = &r.Reason
		}
		views[i] = view
	}
	if because := c.zipBecause(); because != nil {
		byRow := map[string]string{}
		for _, e := range entries {
			if source, err := git.ResolveRemoteSource(e.Source.Source); err == nil {
				byRow[e.Scope+"/"+e.Name] = because[repoName(source.CloneURL)]
			}
		}
		for i, v := range views {
			views[i].ZipBecause = byRow[v.Scope+"/"+v.Name]
		}
	}
	// The rows only say "network", which would hide that git cannot run: missing,
	// or macOS's /usr/bin/git without the command line tools behind it.
	if online && slices.ContainsFunc(views, func(v checkView) bool {
		return v.Reason != nil && *v.Reason == "network"
	}) && exec.Command("git", "--version").Run() != nil {
		deps.Log.Warnf("git has to be installed to check sources served over git: install git and make sure it is on PATH")
	}
	return views
}

// short cuts a content hash for the table.
func short(hash string) string {
	if r := []rune(hash); len(r) > 12 {
		return string(r[:12]) + "…"
	}
	return hash
}

func printChecks(c *Context, views []checkView, online bool) error {
	if c.JSON {
		return output.JSON(c.Stdout, views)
	}
	if len(views) == 0 {
		fmt.Fprintln(c.Stdout, "No locked skills to check.")
		return nil
	}
	rows := [][]string{{"SKILL", "SCOPE", "STATUS", "DETAIL"}}
	outdated, suggest := 0, false
	var kept keptNotes
	for _, v := range views {
		status, detail := v.Status, ""
		kept.add(v.Name, v.Edited, v.Uncompared)
		switch v.Status {
		case update.StatusUpToDate:
			status = "up-to-date"
		case update.StatusUpdateAvailable:
			outdated++
			status, detail = "update-available", short(*v.Current)+" -> "+short(*v.Available)
		case update.StatusRenamed:
			detail = "upstream name is now '" + *v.NewName + "'"
		case update.StatusUncheckable:
			detail = *v.Reason
			suggest = suggest || !online && detail == update.ReasonNetwork
		}
		rows = append(rows, []string{v.Name, v.Scope, status, detail})
	}
	fmt.Fprintln(c.Stdout, output.Table(rows))
	if outdated > 0 {
		fmt.Fprintf(c.Stdout, "%d skill(s) can be updated: aghub-cli apply-update skills <name> --yes (or --outdated for all of them)\n", outdated)
		fmt.Fprint(c.Stdout, kept)
	}
	if suggest {
		fmt.Fprintln(c.Stdout, "note: remote sources report `network` because check is offline by default; pass --online for a real check")
	}
	return nil
}

// refuseManagedTarget guards --write-result, which takes any path and replaces
// it without the mutation lock: aghub's own state is read-only to it. The name,
// the managed directories and the resolved lock paths overlap on purpose.
func refuseManagedTarget(path, root string) error {
	const readOnly = ": --write-result treats it as read-only"
	target := paths.ResolveExisting(path)
	switch name := filepath.Base(target); name {
	case ".skill-lock.json", "skills-lock.json", ".aghub-mutation.lock":
		return fmt.Errorf("--write-result must not be named '%s': that is aghub-managed state and --write-result treats it as read-only", name)
	}
	// By segment, not by resolved prefix: -g knows no project root, yet a
	// project store may be one "../" away.
	segments := strings.Split(filepath.ToSlash(target), "/")
	for i, s := range segments {
		if s == ".aghub" || s == ".agents" && i+1 < len(segments) && segments[i+1] == "skills" {
			return errors.New("--write-result must not target managed skill content under .aghub or .agents/skills" + readOnly)
		}
	}
	locks := []string{lock.GlobalPath(), lock.LocalPath("")}
	if root != "" {
		locks = append(locks, lock.LocalPath(root))
	}
	for _, managed := range locks {
		resolved := paths.ResolveExisting(managed)
		// Those filesystems ignore case.
		if resolved == target || (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && strings.ToLower(resolved) == strings.ToLower(target) {
			return fmt.Errorf("--write-result must not target a skill lock (%s)%s", paths.Native(managed), readOnly)
		}
	}
	return nil
}

func writeSidecar(path string, scope Scope, started string, online bool, views []checkView) error {
	if err := refuseManagedTarget(path, scope.ProjectRoot()); err != nil {
		return err
	}
	sidecar := checkSidecar{StartedAt: started, FinishedAt: lock.Now(), Online: online, Scope: scope.Label(), Results: views}
	for _, v := range views {
		switch {
		case v.Status == update.StatusUpdateAvailable:
			sidecar.UpdateAvailable++
		case v.Status != update.StatusUncheckable:
		case online && *v.Reason == update.ReasonAuth:
			sidecar.NeedsAuth++
		case online && (*v.Reason == update.ReasonNetwork || *v.Reason == update.ReasonTimeout):
			sidecar.Failed++
		default:
			sidecar.Skipped++
		}
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("--write-result path is a directory, not a file: %s", paths.Native(path))
	}
	body, err := output.Marshal(sidecar)
	if err != nil {
		return err
	}
	if err := lock.AtomicWrite(path, append(body, '\n')); err != nil {
		return &model.ContextError{Context: "write sidecar " + path, Cause: err}
	}
	return nil
}
