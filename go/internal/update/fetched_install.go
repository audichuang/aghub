package update

// The Fetched Source install the HTTP API offers (crates/skill-update
// fetched_install.rs): the agent check with a row per agent, and the one lock
// source an install records. No command of this CLI calls the two plans.

import (
	"errors"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skills"
)

// InstallRow is one (skill, agent) row of an install result; Error "" is success.
type InstallRow struct {
	Name, Agent, Error string
	Refused            error // set when the content itself was refused, or is not what was judged
}

// AgentRejection names, per requested agent, why nothing was installed.
type AgentRejection struct{ perAgent []InstallRow }

func (r *AgentRejection) Error() string { return "unknown agent requested" }

// Rows are label-major: every agent in request order within each label.
func (r *AgentRejection) Rows(labels []string) []InstallRow {
	var out []InstallRow
	for _, label := range labels {
		for _, row := range r.perAgent {
			row.Name = label
			out = append(out, row)
		}
	}
	return out
}

// InstallAgents are the requested ids in request order, duplicates kept.
type InstallAgents struct {
	IDs   []string
	Types []model.AgentType
}

// ParseAgents refuses the whole request when one id is unknown.
func ParseAgents(ids []string) (InstallAgents, error) {
	out := InstallAgents{IDs: ids}
	rejected := &AgentRejection{}
	unknown := false
	for _, id := range ids {
		agent, err := model.ParseAgent(id)
		row := InstallRow{Agent: id, Error: "Another requested agent is invalid; nothing was written"}
		if err != nil {
			row.Error, unknown = "Unknown agent '"+id+"'", true
		}
		out.Types = append(out.Types, agent)
		rejected.perAgent = append(rejected.perAgent, row)
	}
	if unknown {
		return InstallAgents{}, rejected
	}
	return out, nil
}

// installLockSource is the lock coordinate an install records.
func installLockSource(resolved git.ResolvedRemoteSource, ref *string) skill.LockSource {
	return skill.LockSource{Source: resolved.LockSource(), SourceType: string(resolved.SourceType),
		SourceURL: resolved.SourceURL, Ref: ref}
}

// recordedRefs are the refs the entries of source are pinned to, the default
// branch (nil) first.
func recordedRefs(entries []lockEntry, source string) []*string {
	var out []*string
	for _, e := range entries {
		if e.path != nil && sourceMatches(source, e.source, e.sourceURL, e.sourceType) &&
			!slices.ContainsFunc(out, func(ref *string) bool { return opt(ref) == opt(e.ref) }) {
			out = append(out, e.ref)
		}
	}
	slices.SortFunc(out, func(a, b *string) int { return strings.Compare(opt(a), opt(b)) })
	return out
}

// importRef is the ref an import records: the asked one, else the scope's
// cohort, else the remote's default branch.
func importRef(explicit *string, recorded []*string, remoteDefault func() *string) *string {
	switch {
	case explicit != nil:
		return explicit
	case len(recorded) > 0:
		return recorded[0]
	}
	return remoteDefault()
}

func branchName(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

// cohortUnchanged refuses, under the mutation lock, a repin since the fetch.
func cohortUnchanged(scope model.WriteScope, source string, expected *string) func() error {
	return func() error {
		name := func(ref *string) string {
			if ref == nil {
				return "the default branch"
			}
			return *ref
		}
		recorded := recordedRefs(entriesOf(scope), source)
		// One install records one ref; a mixed cohort is source sync's refusal.
		if len(recorded) > 1 {
			names := make([]string, len(recorded))
			for i, ref := range recorded {
				names[i] = "'" + name(ref) + "'"
			}
			return model.ValidationFailed("This source's skills are pinned to more than one ref in this scope (" +
				strings.Join(names, ", ") + "); nothing was written. Run `source sync` with --ref to put them on one ref first")
		}
		if len(recorded) == 1 && opt(recorded[0]) != opt(expected) {
			return model.ValidationFailed("This source is now pinned to '" + name(recorded[0]) + "' in this scope, not the '" +
				name(expected) + "' this install fetched; nothing was written. Re-run to install from the current ref")
		}
		return nil
	}
}

// PreparedInstall is a commit-pinned tree bound to the scope its ref was
// decided in. The caller removes Tree.
type PreparedInstall struct {
	Tree   *Fetched
	source skill.LockSource
	scope  model.WriteScope
	// recheck refuses a repin under the lock; nil for a ref the caller named.
	recheck func() error
	items   []installItem
}

type installItem struct{ label, path string }

// Errors of the stage before a remote install, besides a FetchError.
var (
	ErrInstallPath    = errors.New("invalid skill path")
	ErrCohortMismatch = errors.New("the scope's cohort ref differs from the scanned branch")
)

// FetchRemoteInstall resolves and fetches source, unlocked, and selects the
// requested skills (all of them when none is named or all is set).
func (d Deps) FetchRemoteInstall(source string, scope model.WriteScope, requested []string, all bool) (*PreparedInstall, error) {
	resolved, err := git.ResolveRemoteSource(source)
	if err != nil {
		return nil, networkError(err.Error())
	}
	// The ref is named first and then exactly that ref is resolved, so a moving
	// default branch cannot separate the bytes from the recorded name.
	ref := importRef(nil, recordedRefs(entriesOf(scope), source), func() *string {
		repo := d.NewRepository()
		defer repo.Close()
		return branchName(repo.DefaultBranch(sourceRef(source, nil), d.Token(source)))
	})
	tree, err := d.open(sourceRef(source, ref), nil, true)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*PreparedInstall, error) {
		tree.Remove()
		return nil, err
	}
	found, err := skill.DiscoverRepoSkills(tree.Root, nil, true)
	if err != nil && !errors.Is(err, skill.ErrNoSkillsFound) {
		return fail(err)
	}
	selected, err := skill.SelectRepoSkills(found, requested, all, func(s skill.RepoSkill) string { return s.Name })
	if err != nil {
		return fail(err)
	}
	p := &PreparedInstall{Tree: tree, source: installLockSource(resolved, ref), scope: scope,
		recheck: cohortUnchanged(scope, resolved.SourceURL, ref)}
	for _, s := range selected {
		p.items = append(p.items, installItem{s.Name, skill.LockSkillFilePath(s.RelativeDir)})
	}
	return p, nil
}

// FetchCatalogInstall is FetchRemoteInstall as the HTTP route does it: it picks
// from the catalog, in catalog order, and fetches only the chosen folders.
func (d Deps) FetchCatalogInstall(source string, scope model.WriteScope, requested []string, all bool) (*PreparedInstall, error) {
	resolved, err := git.ResolveRemoteSource(source)
	if err != nil {
		return nil, networkError(err.Error())
	}
	repo := d.NewRepository()
	defer repo.Close()
	token := d.Token(source)
	ref := importRef(nil, recordedRefs(entriesOf(scope), source), func() *string {
		return branchName(repo.DefaultBranch(sourceRef(source, nil), token))
	})
	pinned, err := repo.Resolve(sourceRef(source, ref), token)
	if err != nil {
		return nil, err
	}
	catalog, err := repo.Catalog(pinned)
	if err != nil {
		return nil, err
	}
	selected, err := skill.SelectRepoSkills(catalog, requested, all, func(s CatalogSkill) string { return s.Name })
	if err != nil {
		return nil, err
	}
	p := &PreparedInstall{source: installLockSource(resolved, ref), scope: scope,
		recheck: cohortUnchanged(scope, resolved.SourceURL, ref)}
	for _, s := range selected {
		p.items = append(p.items, installItem{s.Name, skill.LockSkillFilePath(s.Folder)})
	}
	if p.Tree, err = repo.FetchSkills(pinned, p.Folders()); err != nil {
		return nil, err
	}
	return p, nil
}

// ClaimInstall is the pre-fetch half of an install out of a scanned session.
type ClaimInstall struct {
	URL             string // the session's, the cohort key
	Scope           model.WriteScope
	RequestedBranch *string
	CurrentBranch   string // the branch the scan fetched
	SkillPaths      []string
}

// PlanClaimInstall decides the ref, then refuses a cohort the scan did not
// fetch, then a path outside the tree. Set Tree before installing. The cohort
// is returned with ErrCohortMismatch.
func PlanClaimInstall(c ClaimInstall) (p *PreparedInstall, cohort string, err error) {
	resolved, err := git.ResolveRemoteSource(c.URL)
	if err != nil {
		return nil, "", networkError(err.Error())
	}
	ref := importRef(c.RequestedBranch, recordedRefs(entriesOf(c.Scope), c.URL),
		func() *string { return branchName(c.CurrentBranch) })
	if ref != nil && *ref != c.CurrentBranch {
		return nil, *ref, ErrCohortMismatch
	}
	p = &PreparedInstall{source: installLockSource(resolved, ref), scope: c.Scope}
	for _, raw := range c.SkillPaths {
		folder, err := skill.ParsePath(raw)
		if err != nil {
			return nil, "", ErrInstallPath
		}
		p.items = append(p.items, installItem{raw, skill.LockSkillFilePath(string(folder))})
	}
	// Only a ref taken from the scope's cohort is re-checked under the lock.
	if c.RequestedBranch == nil {
		p.recheck = cohortUnchanged(c.Scope, resolved.SourceURL, ref)
	}
	return p, "", nil
}

// Folders are the skill folders the install needs in its Tree.
func (p *PreparedInstall) Folders() []Folder {
	out := make([]Folder, 0, len(p.items))
	for _, item := range p.items {
		if folder, ok := folderOf(item.path); ok {
			out = append(out, Folder{Path: folder})
		}
	}
	return out
}

// FolderOf is the repo folder a lock's skillPath names.
func FolderOf(skillPath string) (skill.Path, bool) { return folderOf(skillPath) }

// Install installs every item, taking the mutation lock per skill.
func (p *PreparedInstall) Install(m skills.Mutation, agents InstallAgents, render func(error) string) []InstallRow {
	m.Scope = p.scope
	var rows []InstallRow
	for _, item := range p.items {
		var report skills.FetchedReport
		file, ok := skillFile(p.Tree.Root, item.path)
		err := git.Stopped()
		if err == nil && !(ok && paths.Exists(file)) {
			err = ErrInvalidSkillPath
		}
		if err == nil {
			wanted := fetchedSkill(file, p.source, item.path, p.Tree.Snapshot.CommitOID, nil)
			wanted.Unchanged = p.recheck
			report, err = m.InstallFetched(wanted, agents.Types)
		}
		if err != nil {
			message := render(err)
			var refused error
			var findings *skills.FindingsError
			var changed *skills.ResyncError
			if errors.As(err, &findings) || errors.As(err, &changed) {
				refused = err
			}
			for _, agent := range agents.IDs {
				rows = append(rows, InstallRow{item.label, agent, message, refused})
			}
			continue
		}
		for i, result := range report.Results[:min(len(report.Results), len(agents.IDs))] {
			row := InstallRow{Name: item.label, Agent: agents.IDs[i], Error: result.Error}
			if result.Error == "" {
				row.Name = report.Name
			}
			rows = append(rows, row)
		}
	}
	return rows
}
