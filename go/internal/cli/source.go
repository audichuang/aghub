package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/update"
)

func (a *app) sourceCmd() *cobra.Command {
	leaf := func(use, short string, args int) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(args)}
	}
	ref := func(cmd *cobra.Command, usage string) {
		cmd.Flags().String("ref", "", usage)
		valued(cmd, "ref", "<GIT_REF>")
		aliasFlag(cmd, "git-ref", "ref")
	}

	diff := leaf("diff <SOURCE>", "Show how a source's current content differs from your installed skills", 1)
	diff.RunE = a.run(func(c *Context, args []string) error {
		var gitRef *string
		if f := diff.Flags().Lookup("ref"); f.Changed {
			value := f.Value.String()
			gitRef = &value
		}
		return diffSource(c, args[0], gitRef)
	})
	diff.Long = "ALWAYS fetches over the network — there is no offline mode, unlike `check`, which is offline by default. Private repos read GIT_PASSWORD (any host) or GITHUB_TOKEN (github.com https-only) from the environment, else your git credential helper (e.g. `gh auth login`). In a sandbox with no egress this fails; that is expected."
	argHelp(diff, "<SOURCE>", "Repo the skills came from: `owner/repo`, an https git URL, or a source id from `source list`")
	ref(diff, "Branch/tag/commit to compare against (defaults to each skill's locked ref)")
	diff.Flags().Bool("online", false, "Accepted and ignored")
	hidden(diff, "online")

	sync := leaf("sync <SOURCE>", "Install skills from a git repo, and refresh ones already installed", 1)
	sync.Aliases = []string{"install"}
	sync.Annotations = map[string]string{visibleAlias: "install"}
	sync.Long = "This is also the INSTALL entry point — there is no separate `source add`. Neither --install-missing nor --update means \"report only\": both preview unless --yes is passed, and --yes with NEITHER is refused. Private repos read GIT_PASSWORD (any host) or GITHUB_TOKEN (github.com only) from the environment, else your git credential helper (e.g. `gh auth login`). Runnable examples are at the end of this help."
	sync.Example = `  aghub-cli -p source sync <owner/repo> --install-missing --yes
  aghub-cli -p source sync <owner/repo> --skill <name> --install-missing --yes`
	argHelp(sync, "<SOURCE>", "Repo to sync from: `owner/repo`, an https git URL, or a source id from `source list`")
	ref(sync, "Branch/tag/commit to fetch (defaults to each skill's locked ref)")
	f := sync.Flags()
	f.Bool("update", false, "Refresh outdated installed skills in the selected scope. Updates replace the scoped Master and resync existing referrers; `-a/--agent` does not narrow update targets (it applies to install/relink actions only)")
	f.Bool("install-missing", false, "Install missing skills, or idempotently repair explicitly named skills, for the roster selected by `-a/--agent`")
	// Comma-separated: split each value on "," when using it.
	f.StringArray("skill", nil, "Only act on these skills (comma-separated names, as shown in the NAME column of `source diff`). Narrows the overview and both --install-missing and --update; unknown names are reported. With --install-missing it ENSURES each named skill is linked for the target agent(s) even when already installed (idempotent repair) — combine with `-a all` to (re)link a named skill across every supported agent. Without it, every matching skill in the source is targeted")
	valued(sync, "skill", "<NAME>")
	f.Bool("universal", false, "Deprecated no-op")
	hidden(sync, "universal")
	f.Bool("yes", false, "Actually install/update. Without it sync only previews")
	f.String("archive", "", "Read the source from a repository ZIP downloaded with a browser instead of fetching it: no network at all. <SOURCE> and --ref say what it is recorded as, so a later run updates it")
	valued(sync, "archive", "<ZIP>")
	overwriteEditsFlag(sync)
	acceptFindingsFlag(sync)

	rename := leaf("accept-rename <OLD_NAME> <NEW_NAME>", "Accept an upstream rename: install the new name and remove the old one as a single transaction (rolls back on any failure)", 2)
	argHelp(rename, "<OLD_NAME>", "Locked name of the skill that was renamed upstream — the `previousName` of a `renamed` row in `source diff --json`")
	argHelp(rename, "<NEW_NAME>", "New upstream name — the `name` of that same `renamed` row (`check --online` calls the same value `newName`)")
	ref(rename, "Branch/tag/commit to read the new name from (defaults to the locked ref)")
	rename.Flags().Bool("yes", false, "Actually commit the rename. Without it accept-rename only previews")
	overwriteEditsFlag(rename)
	acceptFindingsFlag(rename)
	sync.RunE = a.run(func(c *Context, args []string) error { return syncRun(c, sync, args[0]) })
	rename.RunE = a.run(func(c *Context, args []string) error { return acceptRename(c, rename, args[0], args[1]) })

	list := leaf("list", "List the git sources the installed skills came from", 0)
	list.RunE = a.run(func(c *Context, _ []string) error { return listSources(c) })

	return a.group(&cobra.Command{Use: "source", Short: "Install skills from a git repo, and manage the repos already installed from. `source sync` (alias `install`) is the install entry point"},
		list, diff, sync, rename)
}

// sourceToken is the credential for source: GIT_PASSWORD on any host, then
// GITHUB_TOKEN on github.com only, then the git credential helpers, which key
// their answer on the clone URL's host.
func sourceToken(source string) string {
	if token := os.Getenv("GIT_PASSWORD"); strings.TrimSpace(token) != "" {
		return token
	}
	if git.IsGithubComHost(update.CredentialHost(source)) {
		if token := os.Getenv("GITHUB_TOKEN"); strings.TrimSpace(token) != "" {
			return token
		}
	}
	resolved, err := git.ResolveRemoteSource(source)
	if err != nil {
		return ""
	}
	authority, ok := strings.CutPrefix(resolved.CloneURL, "https://")
	// Userinfo in the source is already the caller's credential.
	if authority, _, _ = strings.Cut(authority, "/"); !ok || strings.Contains(authority, "@") {
		return ""
	}
	token, _ := git.CredentialFillPassword(resolved.CloneURL)
	return token
}

type sourceView struct {
	Source     string `json:"source"`
	Scope      string `json:"scope"`
	SkillCount int    `json:"skillCount"`
	SourceURL  string `json:"sourceUrl"`
	SourceType string `json:"sourceType"`
}

func listSources(c *Context) error {
	if _, err := readLocksChecked(c.Scope); err != nil {
		return err
	}
	summaries := update.ListSources(readScopes(c.Scope))
	// Unlike Rust: a token recorded in a lock is never printed back.
	for i := range summaries {
		summaries[i].Source = git.RedactSourceCredentials(summaries[i].Source)
		summaries[i].SourceURL = git.RedactSourceCredentials(summaries[i].SourceURL)
	}
	if c.JSON {
		views := []sourceView{}
		for _, s := range summaries {
			views = append(views, sourceView(s))
		}
		return output.JSON(c.Stdout, views)
	}
	if len(summaries) == 0 {
		fmt.Fprintln(c.Stdout, "No installed sources.")
		return nil
	}
	rows := [][]string{{"SOURCE", "SCOPE", "SKILLS", "URL"}}
	for _, s := range summaries {
		rows = append(rows, []string{s.Source, s.Scope, strconv.Itoa(s.SkillCount), s.SourceURL})
	}
	fmt.Fprintln(c.Stdout, output.Table(rows))
	return nil
}

type diffSkillView struct {
	Name               string  `json:"name"`
	State              string  `json:"state"`
	SkillPath          string  `json:"skillPath"`
	Reason             string  `json:"reason,omitempty"`
	PreviousName       *string `json:"previousName,omitempty"`
	UpstreamCommitTime string  `json:"upstreamCommitTime,omitempty"` // installedOutdated only
	Edited             bool    `json:"edited,omitempty"`             // an update would replace the user's edits
	Uncompared         string  `json:"uncompared,omitempty"`         // why nobody can tell whether they are
}

type diffScopeView struct {
	Scope  string          `json:"scope"`
	Origin string          `json:"origin"` // the repository this scope was judged against
	Skills []diffSkillView `json:"skills"`
}

func diffRow(r update.SkillDiff) diffSkillView {
	var previous *string
	if r.State == update.StateRenamed { // a lock can hold an entry named ""
		previous = &r.PreviousName
	}
	return diffSkillView{r.Name, r.State, r.SkillPath, r.Reason, previous, r.UpstreamCommitTime, r.Edited, r.Uncompared}
}

func diffSource(c *Context, source string, ref *string) error {
	if _, err := readLocksChecked(c.Scope); err != nil {
		return err
	}
	source = strings.TrimSpace(source)
	differ := &update.Differ{Deps: updateDeps(c)}
	defer differ.Close()

	views := []diffScopeView{}
	for _, scope := range readScopes(c.Scope) {
		origin, rows, err := differ.Source(source, ref, scope)
		if err != nil {
			return refusalError(source, err)
		}
		view := diffScopeView{Scope: scope.Kind().Label(), Origin: origin, Skills: []diffSkillView{}}
		for _, r := range rows {
			view.Skills = append(view.Skills, diffRow(r))
		}
		views = append(views, view)
	}
	if c.JSON {
		return output.JSON(c.Stdout, views)
	}

	rows := [][]string{{"STATE", "NAME", "SKILL_PATH", "SCOPE"}}
	origins := map[string]bool{}
	var kept keptNotes
	for _, v := range views {
		origins[v.Origin] = true
		for _, s := range v.Skills {
			rows = append(rows, []string{s.State, s.Name, s.SkillPath, v.Scope})
			kept.add(s.Name, s.Edited, s.Uncompared)
		}
	}
	fmt.Fprintln(c.Stdout, output.Table(rows))
	fmt.Fprint(c.Stdout, kept)
	if len(origins) > 1 {
		fmt.Fprintf(c.Stderr, "note: '%s' resolves to a different repository per scope; each scope was diffed against its own:\n",
			git.RedactSourceCredentials(source))
		for _, v := range views {
			fmt.Fprintf(c.Stderr, "  %s: %s\n", v.Scope, v.Origin)
		}
	}
	return nil
}

// The reasons that can refuse a source, as the Rust message spells them.
var reasonNames = map[string]string{
	update.ReasonLocal: "Local", update.ReasonSSH: "Ssh", update.ReasonUnsupportedScheme: "UnsupportedScheme",
}

// refusalError words a refusal with this surface's flags and variables.
func refusalError(source string, err error) error {
	var refusal *update.Refusal
	if !errors.As(err, &refusal) {
		return err
	}
	source = git.RedactSourceCredentials(source)
	switch {
	case refusal.Kind == update.Ambiguous:
		return fmt.Errorf("source '%s' matches %d repositories:\n  %s\nRun it again with the SOURCE_URL of the one you mean.",
			source, len(refusal.Origins), strings.Join(refusal.Origins, "\n  "))
	case refusal.Kind == update.NeedsCredential:
		return errors.New("Could not read this source. Either it needs a credential (log in with git — e.g. `gh auth login` — or set GIT_PASSWORD for any host, or GITHUB_TOKEN for github.com, in the environment) or the repo/ref does not exist or is not visible to the credential already in use.")
	case refusal.Kind == update.FetchFailed:
		return fmt.Errorf("Failed to fetch source repository '%s': %s", source, git.RedactSourceCredentials(refusal.Detail))
	case refusal.Reason == update.ReasonAmbiguousHost:
		return fmt.Errorf("source '%s' has a skill recorded without its host (a self-hosted GitLab?); reinstall that skill from the real URL", source)
	}
	return fmt.Errorf("source '%s' cannot be fetched (%s); only HTTPS / owner/repo git sources are supported",
		source, reasonNames[refusal.Reason])
}
