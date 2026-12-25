package skills

// Deleting the skill at one path, and one skill in several scopes. The CLI has
// no command for either: the HTTP API and the desktop delete dialog use them.

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// Why a path names no deletable skill. The texts carry no path: they reach an
// API answer verbatim.
var (
	errNotSkillRoot = errors.New("Refusing to delete: the target must be a skill directory with " +
		"its own readable SKILL.md, or that SKILL.md itself")
	errUnresolvable = errors.New("Refusing to delete: source_path could not be resolved " +
		"(unreadable, or a symlink loop)")
)

func hasParentDir(path string) bool {
	return slices.ContainsFunc(components(path), func(c component) bool { return c.name == ".." })
}

// skillDirAt is the skill directory source names: itself, or the parent of a
// SKILL.md. A missing SKILL.md still names its parent, so that the caller
// answers "already gone"; any other file is refused.
func skillDirAt(source string) (string, error) {
	info, err := os.Stat(source)
	switch {
	case err == nil && info.IsDir():
		return source, nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", errUnresolvable
	}
	if parts := components(source); len(parts) > 0 && parts[len(parts)-1].name == "SKILL.md" {
		return trimSeparators(source[:parts[len(parts)-1].start]), nil
	}
	return "", errNotSkillRoot
}

// skillNameAt is the name in dir's own SKILL.md, which must sit in the folder
// an install gives that name: a category folder is not a skill.
func skillNameAt(dir string) (string, error) {
	file := paths.Join(dir, "SKILL.md")
	info, err := os.Stat(file)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return "", errUnresolvable
	case err != nil || !info.Mode().IsRegular():
		return "", errNotSkillRoot
	}
	parsed, err := skill.Parse(file)
	if err != nil {
		return "", errNotSkillRoot
	}
	parts := components(dir)
	if len(parts) == 0 || parts[len(parts)-1].name != sanitize.Name(parsed.Name) {
		return "", errNotSkillRoot
	}
	return parsed.Name, nil
}

// readDirOf is the deepest directory a requested agent reads that holds the
// entry at, which must be where the loaded skill s lives.
func (r Remover) readDirOf(at string, s model.Skill, name string, requested []model.AgentType, roots []string) (string, error) {
	entry, best, found := entryIdentity(at), "", false
	for _, agent := range requested {
		for _, dir := range readPaths(agent, r.root(), r.resources()) {
			root := resolved(dir)
			if !samePath(entry, root) && within(entry, root) && containedIn(dir, roots, false) &&
				(!found || len(components(dir)) >= len(components(best))) {
				best, found = dir, true
			}
		}
	}
	if !found {
		return "", model.InvalidConfig("requested skill location is not in an in-scope read directory")
	}
	listed, unlisted := partialSkills(best)
	if unlisted {
		return "", model.InvalidConfig("requested skill location could not be fully read")
	}
	var masters []string
	for _, other := range listed {
		if root := Root(other); other.Name == name && root != "" {
			masters = addPath(masters, resolved(root))
		}
	}
	if len(masters) > 1 {
		return "", model.InvalidConfig("requested skill location is ambiguous: multiple Masters have this name")
	}
	if root := Root(s); root == "" || !samePath(resolved(root), resolved(at)) {
		return "", model.InvalidConfig("requested skill location does not match the loaded Master")
	}
	return best, nil
}

// RemoveAt deletes the skill at source, a skill directory or its SKILL.md, for
// request.Agents. Name and AllAgents are ignored: only that entry goes.
func (r Remover) RemoveAt(source string, request RemovalRequest) (RemovalResponse, error) {
	var none RemovalResponse
	if len(request.Agents) == 0 {
		return none, model.InvalidConfig("No valid agent was provided")
	}
	first := request.Agents[0]
	var agentDirs []string
	for _, agent := range request.Agents {
		agentDirs = append(agentDirs, readPaths(agent, r.root(), r.resources())...)
	}
	source = expandTilde(source)

	// A plugin's path answers MANAGED_RESOURCE whatever else is wrong with it.
	owned := func() error {
		label := source
		if dir, err := skillDirAt(source); err == nil {
			label = dir
			if name, err := skillNameAt(dir); err == nil {
				label = name
			}
		}
		return RefuseOwned(request.Plugins, source, label, "delete")
	}
	refuse := func(why string) error {
		if err := owned(); err != nil {
			return err
		}
		return model.InvalidConfig(why)
	}

	// A ".." is accepted only as part of a skills directory's own spelling.
	if hasParentDir(source) && !slices.ContainsFunc(agentDirs, func(dir string) bool {
		rest, ok := stripPrefix(source, dir)
		return ok && !hasParentDir(rest)
	}) {
		return none, refuse("Refusing to delete: source_path must not contain '..' under the agent skills directories")
	}
	dir, err := skillDirAt(source)
	if err != nil {
		return none, refuse(err.Error())
	}
	if !paths.Exists(dir) {
		var out RemovalResponse
		for _, agent := range request.Agents {
			out.Rows = append(out.Rows, absentRow(agent))
		}
		return out, nil
	}
	if err := owned(); err != nil {
		return none, err
	}

	roots := allowedRoots(agentDirs, r.root())
	outside := model.InvalidConfig("Refusing to delete: resolved path is not strictly inside an allow-listed skills root")
	if !containedIn(dir, roots, true) {
		return none, outside
	}
	for _, agent := range request.Agents {
		read := readPaths(agent, r.root(), r.resources())
		if !slices.ContainsFunc(read, func(p string) bool { return within(dir, p) }) {
			return none, model.InvalidConfig("Path '" + dir + "' is not in agent's skills directories: " + strings.Join(read, ", "))
		}
	}

	beforeCommit()
	if !request.DryRun {
		held, err := r.guard("delete skill by path")
		if err != nil {
			return none, err
		}
		defer held.Release()
	}
	// What the path resolves to may have changed while waiting for the lock.
	if !containedIn(dir, roots, true) {
		return none, outside
	}
	if err := owned(); err != nil {
		return none, err
	}
	name, err := skillNameAt(dir)
	if err != nil {
		return none, model.InvalidConfig(err.Error())
	}
	loaded, err := r.Load(first)
	if err != nil {
		return none, model.InvalidConfig("Failed to load agent skills: " + err.Error())
	}

	var result removalOutcome
	s := find(loaded, name)
	if s != nil && s.CanonicalPath != nil || isLink(dir) {
		result, err = r.plannedAt(loaded, first, name, dir, false, request.DryRun, request.Agents, nil)
	} else {
		dirs := allSkillDirs(r.root(), r.resources())
		unmanaged := r.unmanagedDirs(dirs, request.Agents)
		copied := model.Skill{Name: name, SourcePath: &dir}
		plan := r.planCopy(copied, sanitize.Name(name), dirs, unmanaged, roots, false, request.Agents)
		v := r.evaluate(&plan, name, readPaths(first, r.root(), r.resources()), nil, dirs, false, request.Agents)
		result, err = r.settle(plan, v, !request.DryRun, false, first, roots, name, request.Agents...)
	}
	if err != nil {
		return none, err
	}

	out := RemovalResponse{prune: result.prune, managed: r.Managed}
	for _, agent := range request.Agents {
		row := rowFrom(agent, result, request.DryRun)
		row.message = result.verdict.reason
		out.Rows = append(out.Rows, row)
	}
	var removing []string
	if request.DryRun {
		removing = union(out.Rows)
	}
	out.Keepers, out.Unreadable = r.holders(name, removing)
	return out, nil
}

// ScopeRemoval is one scope of a delete across scopes.
type ScopeRemoval struct {
	Remover Remover
	Agents  []model.AgentType
}

// ScopeRemovalRow is one attempted scope; Outcome is "" when Err says why it
// failed.
type ScopeRemovalRow struct {
	Scope   model.WriteScope
	Outcome string
	Err     error
}

// CrossScopeRemoval is the folded result of a delete across scopes.
type CrossScopeRemoval struct {
	Outcome string
	Scopes  []ScopeRemovalRow
	Holders HolderKeys
}

func (resp RemovalResponse) wroteAnything() bool {
	return len(resp.prune.Pruned) > 0 || slices.ContainsFunc(resp.Rows, func(row RemovalRow) bool { return row.executed })
}

func (resp RemovalResponse) refused() bool {
	return slices.ContainsFunc(resp.Rows, func(row RemovalRow) bool { return row.verdict.kind == verdictRefused })
}

// RemoveAcrossScopes deletes name in each scope in turn, each under its own
// lock, and stops at the first that does not finish. A refusal before anything
// was written is returned as it is; after a write it makes the run partial. A
// dry run stops where the commit would.
func RemoveAcrossScopes(name string, targets []ScopeRemoval, dryRun bool, plugins PluginRoots) (CrossScopeRemoval, error) {
	var none, out CrossScopeRemoval
	if len(targets) == 0 || slices.ContainsFunc(targets, func(t ScopeRemoval) bool { return len(t.Agents) == 0 }) {
		return none, model.InvalidConfig("No valid agent was provided")
	}
	roots := plugins()
	wrote, previewed := false, false
	merge := func(into *[]string, ids []string) {
		for _, id := range ids {
			if !slices.Contains(*into, id) {
				*into = append(*into, id)
			}
		}
	}
	for _, target := range targets {
		row := ScopeRemovalRow{Scope: target.Remover.Scope}
		resp, err := target.Remover.Remove(RemovalRequest{Name: name, Agents: target.Agents, DryRun: dryRun, Plugins: roots})
		var view RemovalView
		if err == nil {
			wrote = wrote || resp.wroteAnything()
			view, err = resp.fold(dryRun)
		}
		if err != nil {
			if !wrote {
				return none, err
			}
			row.Err = err
			out.Scopes, out.Outcome = append(out.Scopes, row), removalPartial
			return out, nil
		}
		if holders := resp.Holders(); holders != nil {
			merge(&out.Holders.All, holders.All)
			merge(&out.Holders.Managed, holders.Managed)
			merge(&out.Holders.Unmanaged, holders.Unmanaged)
		}
		row.Outcome = view.Outcome
		out.Scopes = append(out.Scopes, row)
		stopped := dryRun && resp.refused()
		if stopped || view.Outcome == removalKept || view.Outcome == removalPartial {
			out.Outcome = removalKept
			if stopped && previewed || !stopped && (wrote || view.Outcome == removalPartial) {
				out.Outcome = removalPartial
			}
			return out, nil
		}
		previewed = previewed || view.Outcome == removalPreview
		wrote = wrote || view.Outcome == removalRemoved
	}
	out.Outcome = removalAbsent
	for _, outcome := range []string{removalPreview, removalRemoved} {
		if slices.ContainsFunc(out.Scopes, func(row ScopeRemovalRow) bool { return row.Outcome == outcome }) {
			out.Outcome = outcome
		}
	}
	return out, nil
}
