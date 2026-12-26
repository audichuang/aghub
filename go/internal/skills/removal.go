package skills

// Planning, judging and executing the removal of one skill: which entries go,
// which stay for another reader, and whether that takes anything away.

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// AgentSkills is what one agent discovers, for the questions asked of every
// agent.
type AgentSkills struct {
	Agent  model.AgentType
	Skills []model.Skill
}

// Remover is what a skill removal needs from its caller.
type Remover struct {
	Mutation
	// LoadAll reads every agent's skills in Scope, an unreadable one as empty.
	LoadAll func() []AgentSkills
}

func (r Remover) root() string { return r.Scope.ProjectRoot }

func (r Remover) resources() model.ResourceScope { return resourceScope(r.Scope) }

// disabled is the agents the user turned off; an unreadable file turns none off.
func (r Remover) disabled() []model.AgentType {
	off, _, err := settings.ReadDisabled()
	if err != nil {
		r.Log.Warnf("ignoring unreadable agent settings in %q: %v", paths.Native(paths.AppDataDir()), err)
	}
	return off
}

func readPaths(agent model.AgentType, root string, scope model.ResourceScope) []string {
	return agents.Get(agent).SkillReadPaths(root, scope)
}

// ── paths ───────────────────────────────────────────────────────────────────

func has(list []string, path string) bool {
	return slices.ContainsFunc(list, func(p string) bool { return paths.Same(p, path) })
}

func addPath(list []string, path string) []string {
	if has(list, path) {
		return list
	}
	return append(list, path)
}

// containedIn reports whether what target resolves to lies in one of roots, and
// with strictly, is none of them.
func containedIn(target string, roots []string, strictly bool) bool {
	real, err := paths.Canonicalize(target)
	if err != nil {
		return false
	}
	inside := false
	for _, root := range roots {
		if c, err := paths.Canonicalize(root); err == nil {
			root = c
		}
		if strictly && paths.Same(real, root) {
			return false
		}
		inside = inside || paths.Within(real, root)
	}
	return inside
}

// discoveredEntry is the directory discovery listed a skill at, links unresolved.
func discoveredEntry(s model.Skill) (string, bool) {
	if s.SourcePath == nil {
		return "", false
	}
	return paths.Parent(*s.SourcePath), true
}

// entryPaths lists every entry under dir without parsing any, recursing into
// real directories only; unlisted says the list may be short.
func entryPaths(dir string, recurse bool) (out []string, unlisted bool) {
	entries, err := paths.ReadDir(dir)
	if err != nil && !absent(err) {
		unlisted = true
	}
	for _, entry := range entries {
		path := paths.Join(dir, entry.Name())
		out = append(out, path)
		if !recurse {
			continue
		}
		info, err := os.Lstat(path)
		switch {
		case err == nil && info.IsDir():
			more, short := entryPaths(path, true)
			out, unlisted = append(out, more...), unlisted || short
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			unlisted = true
		}
	}
	return out, unlisted
}

// partialSkills is what dir shows, and whether it may hold more.
func partialSkills(dir string) ([]model.Skill, bool) {
	w := walker{}
	w.dir(dir)
	sortByName(w.skills)
	return w.skills, w.unlisted
}

// masterSkills is every Master in store, or an error: a partial list cannot
// answer "not there".
func masterSkills(store string) ([]model.Skill, error) {
	w := walker{skipHidden: true}
	w.dir(store)
	if w.failure != nil {
		return nil, w.failure
	}
	sortByName(w.skills)
	return w.skills, nil
}

func referrerCandidates(dir, safe string) ([]string, bool) {
	out, unlisted := entryPaths(dir, true)
	return addPath(out, paths.Join(dir, safe)), unlisted
}

// candidateEntries is the slot plus every entry discovery lists under name.
func candidateEntries(dir, name, safe string) ([]string, bool) {
	out := []string{paths.Join(dir, safe)}
	found, unlisted := partialSkills(dir)
	for _, s := range found {
		if entry, ok := discoveredEntry(s); ok && s.Name == name {
			out = addPath(out, entry)
		}
	}
	return out, unlisted
}

// ── does the removal take anything away? ────────────────────────────────────

type readEffect struct {
	survivors           []string
	changed, incomplete bool
}

// readEffectAfter asks discovery what readDirs still serve under name once
// deleting is gone. Every "did that take anything away" goes through it.
func readEffectAfter(readDirs []string, name string, deleting []string) readEffect {
	doomed := make([]string, len(deleting))
	for i, path := range deleting {
		doomed[i] = entryIdentity(path)
	}
	before, after := map[string]bool{}, map[string]bool{}
	var out readEffect
	for _, dir := range readDirs {
		found, unlisted := partialSkills(dir)
		out.incomplete = out.incomplete || unlisted
		for _, s := range found {
			entry, ok := discoveredEntry(s)
			if !ok || s.Name != name {
				continue
			}
			real := paths.ResolveExisting(entry)
			before[real] = true
			id := entryIdentity(entry)
			if slices.ContainsFunc(doomed, func(d string) bool { return paths.Within(id, d) }) {
				continue
			}
			if !after[real] {
				after[real] = true
				out.survivors = append(out.survivors, entry)
			}
		}
	}
	out.changed = len(before) != len(after)
	return out
}

// ── readers ─────────────────────────────────────────────────────────────────

// readersOutside lists the agents outside requested that read dir.
func (r Remover) readersOutside(dir string, requested []model.AgentType, includeDisabled bool) []model.AgentType {
	disabled := r.disabled()
	target := paths.ResolveExisting(dir)
	var out []model.AgentType
	for _, d := range agents.All {
		if !includeDisabled && slices.Contains(disabled, d.ID) || slices.Contains(requested, d.ID) {
			continue
		}
		if slices.ContainsFunc(readPaths(d.ID, r.root(), r.resources()), func(read string) bool {
			return paths.Within(target, paths.ResolveExisting(read))
		}) {
			out = append(out, d.ID)
		}
	}
	return out
}

func (r Remover) slotReaders(dir string) int { return len(r.readersOutside(dir, nil, true)) }

// unselectedReaderNeeds reports whether an agent outside the request would lose
// the skill with the Referrer in dir.
func (r Remover) unselectedReaderNeeds(dir, name string, requested []model.AgentType, deleting []string) bool {
	// Disabled agents count here: the initiator may itself be disabled.
	if r.slotReaders(dir) < 2 {
		return false
	}
	return slices.ContainsFunc(r.readersOutside(dir, requested, false), func(agent model.AgentType) bool {
		effect := readEffectAfter(readPaths(agent, r.root(), r.resources()), name, deleting)
		return effect.incomplete || len(effect.survivors) == 0
	})
}

// externalReferrer finds a link in dirs that reaches targetDir. Links ignore
// accepts are collected in ignored instead.
func externalReferrer(targetDir string, dirs []string, name string, ignore func(string) bool, ignored *[]string) (string, bool) {
	target, err := paths.Canonicalize(targetDir)
	if err != nil {
		return "", false
	}
	safe := sanitize.Name(name)
	for _, dir := range dirs {
		entries, unlisted := referrerCandidates(dir, safe)
		if unlisted {
			return dir, true
		}
		for _, entry := range entries {
			if _, err := os.Lstat(entry); err != nil {
				if absent(err) {
					continue
				}
				listed, short := entryPaths(paths.Parent(entry), false)
				leaf := paths.FileName(entry)
				if !short && !slices.ContainsFunc(listed, func(p string) bool {
					return paths.FileName(p) == leaf
				}) {
					continue
				}
				return entry, true
			}
			if !isLink(entry) {
				continue
			}
			real, err := paths.Canonicalize(entry)
			switch {
			case err == nil && paths.Same(real, target):
				if !ignore(entry) {
					return entry, true
				}
				if ignored != nil {
					*ignored = addPath(*ignored, entry)
				}
			case err != nil && !errors.Is(err, fs.ErrNotExist):
				return entry, true
			}
		}
	}
	return "", false
}

// ── git ─────────────────────────────────────────────────────────────────────

func untrackHint(path string) string {
	path = paths.Native(path)
	return path + " is tracked by git, so deleting it is refused; keep authoring it there, or untrack it deliberately with `git rm -r --cached " +
		path + "` (and commit that), then delete again"
}

func gitUndecidedHint(path string) string {
	return "could not tell whether git tracks " + paths.Native(path) + " (git missing, unusable repository or timed out), so deleting it is refused; " +
		"fix git for that repository and delete again, or remove the directory yourself"
}

// ── why one agent's delete keeps a directory ────────────────────────────────

type keepKind int

const (
	keepNone keepKind = iota
	keepMaster
	keepReferrer
	keepGitTracked
	keepGitUnknown
)

func gitKeepHint(kind keepKind, path string) (string, bool) {
	switch kind {
	case keepGitTracked:
		return untrackHint(path), true
	case keepGitUnknown:
		return gitUndecidedHint(path), true
	}
	return "", false
}

func (r Remover) universalMaster(dir string) bool {
	return containedIn(dir, storeRoots(r.root()), true)
}

// sharedSlotGitKeep keeps a real directory in a shared store that git tracks.
func (r Remover) sharedSlotGitKeep(dir string) keepKind {
	if !r.universalMaster(dir) {
		return keepNone
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return keepNone
	}
	switch gitTracked(dir) {
	case gitYes:
		return keepGitTracked
	case gitUndecided:
		return keepGitUnknown
	}
	return keepNone
}

// linkOwnedByRequested: the link sits in a requested agent's private directory,
// so it goes with what it points at.
func (r Remover) linkOwnedByRequested(link string, requested []model.AgentType) bool {
	if len(requested) == 0 {
		return false
	}
	parent := paths.Parent(link)
	real := paths.ResolveExisting(parent)
	var stores []string
	for _, store := range storeRoots(r.root()) {
		stores = append(stores, paths.ResolveExisting(store))
	}
	private := slices.ContainsFunc(requested, func(agent model.AgentType) bool {
		return slices.ContainsFunc(readPaths(agent, r.root(), r.resources()), func(dir string) bool {
			dir = paths.ResolveExisting(dir)
			return !slices.ContainsFunc(stores, func(s string) bool { return paths.Within(dir, s) }) && paths.Within(real, dir)
		})
	})
	return private && len(r.readersOutside(parent, requested, false)) == 0
}

// releasePaths is dir followed by the inbound links the request owns.
func (r Remover) releasePaths(dir string, dirs, roots []string, name string, requested []model.AgentType) []string {
	var links []string
	externalReferrer(dir, dirs, name, func(link string) bool { return r.linkOwnedByRequested(link, requested) }, &links)
	out := []string{dir}
	for _, link := range links {
		if entryExists(link) && !has(out, link) && containedIn(paths.Parent(link), roots, false) {
			out = append(out, link)
		}
	}
	return out
}

func (r Remover) keepReason(dir string, dirs []string, name string, requested []model.AgentType) (keepKind, string) {
	var stores []string
	for _, store := range storeRoots(r.root()) {
		if paths.FileName(store) == ".aghub" {
			stores = append(stores, store)
		}
	}
	if containedIn(dir, stores, true) {
		return keepMaster, ""
	}
	if link, ok := externalReferrer(dir, dirs, name, func(link string) bool { return r.linkOwnedByRequested(link, requested) }, nil); ok {
		return keepReferrer, link
	}
	if len(requested) > 0 && len(r.readersOutside(dir, requested, false)) > 0 {
		return keepMaster, ""
	}
	if len(requested) == 0 && r.universalMaster(dir) {
		return keepMaster, ""
	}
	return r.sharedSlotGitKeep(dir), ""
}

// ── planning ────────────────────────────────────────────────────────────────

type removalPlan struct {
	symlinks                             bool
	paths, skipped, stillReadFrom        []string
	needsConfirm, masterKept, incomplete bool
}

// allSkillDirs is the union of every agent's read directories in the scope.
func allSkillDirs(root string, scope model.ResourceScope) []string {
	var out []string
	for _, d := range agents.All {
		for _, dir := range readPaths(d.ID, root, scope) {
			out = addPath(out, dir)
		}
	}
	return out
}

// unmanagedDirs are those no managed or requested agent reads: nothing inside
// them is aghub's to remove.
func (r Remover) unmanagedDirs(dirs []string, requested []model.AgentType) []string {
	disabled := r.disabled()
	if len(disabled) == 0 {
		return nil
	}
	var managed []string
	for _, d := range agents.All {
		if slices.Contains(disabled, d.ID) && !slices.Contains(requested, d.ID) {
			continue
		}
		managed = append(managed, readPaths(d.ID, "", model.GlobalOnly)...)
		if r.root() != "" {
			managed = append(managed, readPaths(d.ID, r.root(), model.ProjectOnly)...)
		}
	}
	return slices.DeleteFunc(slices.Clone(dirs), func(dir string) bool { return has(managed, dir) })
}

// removalRoots are where this removal may delete: a project one never reaches
// into a global store.
func (r Remover) removalRoots(dirs []string) []string {
	roots := allowedRoots(dirs, r.root())
	if r.root() == "" {
		return roots
	}
	var global []string
	for _, store := range storeRoots("") {
		if real, err := paths.Canonicalize(store); err == nil {
			global = append(global, real)
		}
	}
	return slices.DeleteFunc(roots, func(root string) bool { return has(global, root) })
}

func (r Remover) plan(s model.Skill, ownDir string, dirs []string, allAgents bool, requested []model.AgentType) removalPlan {
	roots := r.removalRoots(dirs)
	safe := sanitize.Name(s.Name)
	var unmanaged []string
	if allAgents {
		unmanaged = r.unmanagedDirs(dirs, requested)
	}
	if s.CanonicalPath == nil {
		return r.planCopy(s, safe, dirs, unmanaged, roots, allAgents, requested)
	}
	if target := Root(s); !allAgents && target != "" && !isLink(target) && paths.IsDir(target) && r.universalMaster(target) &&
		containedIn(target, roots, false) && len(requested) > 0 {
		if kind, _ := r.keepReason(target, dirs, s.Name, requested); kind == keepNone {
			return r.planRelease(target, roots, dirs, s.Name, requested)
		}
	}
	return r.planLinks(s, safe, ownDir, dirs, roots, allAgents, unmanaged, requested)
}

// planLinks removes Referrers, and the Master only when no one is left.
func (r Remover) planLinks(s model.Skill, safe, ownDir string, dirs, roots []string, allAgents bool, unmanaged []string,
	requested []model.AgentType) removalPlan {
	master := Root(s)
	masterReal := ""
	if master != "" {
		masterReal, _ = paths.Canonicalize(master)
	}
	var plan removalPlan
	plan.symlinks, plan.needsConfirm = true, true
	var otherRefs, unresolvable, targetedAnything, referrerKept bool
	type held struct{ dir, entry string }
	var targetedEntries []held
	var holders []string

	for _, dir := range dirs {
		named, _ := candidateEntries(dir, s.Name, safe)
		entries, unlisted := referrerCandidates(dir, safe)
		plan.incomplete = plan.incomplete || unlisted
		if unlisted {
			otherRefs = true
			plan.skipped = addPath(plan.skipped, dir)
		}
		targeted := allAgents && !has(unmanaged, dir) || ownDir != "" && paths.Same(ownDir, dir)
		for _, entry := range entries {
			if _, err := os.Lstat(entry); err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					otherRefs = true
					if has(named, entry) {
						plan.skipped = append(plan.skipped, entry)
					}
				}
				continue
			}
			real, err := paths.Canonicalize(entry)
			switch {
			case err != nil:
				if has(named, entry) && isLink(entry) && targeted {
					if !allAgents {
						targetedEntries = append(targetedEntries, held{dir, entry})
					}
					plan.paths = append(plan.paths, entry)
					targetedAnything = true
				}
				unresolvable = unresolvable || !errors.Is(err, fs.ErrNotExist)
			case masterReal != "" && paths.Same(real, masterReal):
				if !targeted {
					otherRefs = true
					holders = append(holders, entry)
					continue
				}
				if !allAgents {
					targetedEntries = append(targetedEntries, held{dir, entry})
				}
				if isLink(entry) {
					plan.paths = append(plan.paths, entry)
				}
				targetedAnything = true
			}
		}
	}

	if slices.ContainsFunc(holders, func(holder string) bool { return chainPasses(holder, plan.paths) }) {
		referrerKept = true
		for _, path := range plan.paths {
			plan.skipped = addPath(plan.skipped, path)
		}
		plan.paths = nil
	}

	if !allAgents && len(targetedEntries) > 0 {
		deleting := slices.Clone(plan.paths)
		if master != "" {
			deleting = append(deleting, master)
		}
		for _, t := range targetedEntries {
			if r.unselectedReaderNeeds(t.dir, s.Name, requested, deleting) {
				otherRefs, referrerKept = true, true
				plan.skipped = addPath(plan.skipped, t.entry)
				plan.paths = slices.DeleteFunc(plan.paths, func(p string) bool { return paths.Same(p, t.entry) })
			}
		}
	}

	if master != "" {
		switch {
		case otherRefs || unresolvable:
			plan.skipped = append(plan.skipped, master)
		case !targetedAnything && !allAgents:
		case containedIn(master, roots, false):
			plan.paths = append(plan.paths, master)
		default:
			plan.skipped = append(plan.skipped, master) // out of tree: never removed
		}
	}

	plan.masterKept = referrerKept || allAgents && len(plan.paths) == 0 && len(plan.skipped) > 0
	return plan
}

// chainPasses reports whether link reaches its end through one of links.
func chainPasses(link string, links []string) bool {
	if len(links) == 0 {
		return false
	}
	wanted := make([]string, len(links))
	for i, l := range links {
		wanted[i] = entryIdentity(l)
	}
	if has(wanted, entryIdentity(link)) {
		return true
	}
	for hop, n := link, 0; n < 40; n++ {
		next, ok := oneHopTarget(hop)
		if !ok {
			break
		}
		if hop = next; has(wanted, entryIdentity(hop)) {
			return true
		}
	}
	return false
}

func pushContained(path string, roots []string, plan *removalPlan) {
	if containedIn(path, roots, false) {
		plan.paths = append(plan.paths, path)
	} else {
		plan.skipped = append(plan.skipped, path)
	}
}

// planCopy removes real directories: a skill that is not linked from a Master.
func (r Remover) planCopy(s model.Skill, safe string, dirs, unmanaged, roots []string, allAgents bool,
	requested []model.AgentType) removalPlan {
	var plan removalPlan
	if allAgents {
		plan.needsConfirm = true
		for _, dir := range dirs {
			if has(unmanaged, dir) {
				continue
			}
			entries, unlisted := candidateEntries(dir, s.Name, safe)
			plan.incomplete = plan.incomplete || unlisted
			if unlisted {
				plan.skipped = addPath(plan.skipped, dir)
			}
			for _, entry := range entries {
				if !paths.Exists(entry) || has(plan.paths, entry) {
					continue
				}
				if hint, ok := gitKeepHint(r.sharedSlotGitKeep(entry), entry); ok {
					r.Log.Warnf("%s", hint)
					plan.skipped = append(plan.skipped, entry)
					continue
				}
				pushContained(entry, roots, &plan)
			}
		}
		return plan
	}

	target := Root(s)
	if target == "" || !paths.Exists(target) {
		return plan
	}
	kind, link := r.keepReason(target, dirs, s.Name, requested)
	switch kind {
	case keepNone:
		return r.planRelease(target, roots, dirs, s.Name, requested)
	case keepMaster:
		plan.masterKept = true
		plan.skipped = append(plan.skipped, target)
	case keepReferrer:
		if r.universalMaster(target) {
			plan.masterKept = true
			plan.skipped = append(plan.skipped, target, link)
		} else {
			r.Log.Warnf("keeping %s: %s still references it", paths.Native(target), paths.Native(link))
			plan.skipped = append(plan.skipped, target)
		}
	default:
		plan.masterKept = true
		hint, _ := gitKeepHint(kind, target)
		r.Log.Warnf("%s", hint)
		plan.skipped = append(plan.skipped, target)
	}
	return plan
}

// planRelease deletes a directory nobody outside the request reads.
func (r Remover) planRelease(target string, roots, dirs []string, name string, requested []model.AgentType) removalPlan {
	plan := removalPlan{needsConfirm: r.universalMaster(target)}
	if containedIn(target, roots, false) {
		plan.paths = r.releasePaths(target, dirs, roots, name, requested)
	} else {
		plan.skipped = []string{target}
	}
	return plan
}

// ── verdict ─────────────────────────────────────────────────────────────────

type verdictKind int

const (
	verdictRemoved verdictKind = iota
	verdictKept
	verdictRefused
	verdictPartial
	verdictLockOnly
	verdictAbsent
)

type verdict struct {
	kind   verdictKind
	held   []string // what a kept skill is still read from
	reason string   // why a removal is refused
	cause  string   // "git" or "shared", and the path it was refused for
	path   string
}

func (v verdict) masterKept() bool { return v.kind == verdictKept || v.kind == verdictRefused }

// evaluate decides whether the planned removal (with what earlier rows of the
// same batch take) does anything, keeps the skill, or must be refused.
func (r Remover) evaluate(plan *removalPlan, name string, readDirs, prior, dirs []string, allAgents bool,
	requested []model.AgentType) verdict {
	deleting := append(slices.Clone(plan.paths), prior...)
	effect := readEffectAfter(readDirs, name, deleting)
	if len(deleting) > len(plan.paths) && !effect.incomplete && (effect.changed || len(effect.survivors) == 0) {
		plan.masterKept = false
	}
	if effect.changed {
		for _, survivor := range effect.survivors {
			plan.skipped = addPath(plan.skipped, survivor)
		}
	}
	unmanaged := r.unmanagedDirs(dirs, requested)

	var still []string
	for _, path := range append(slices.Clone(effect.survivors), plan.skipped...) {
		still = addPath(still, path)
	}
	reported := !plan.masterKept && !slices.ContainsFunc(effect.survivors, func(survivor string) bool {
		real := paths.ResolveExisting(survivor)
		return !slices.ContainsFunc(plan.skipped, func(kept string) bool { return paths.Same(paths.ResolveExisting(kept), real) })
	})
	sparedAll := reported && len(plan.paths) == 0 && len(effect.survivors) > 0
	blocks := len(effect.survivors) > 0 && !effect.changed && !sparedAll
	if allAgents {
		blocks = len(effect.survivors) > 0 || effect.incomplete
	}

	if blocks {
		where := paths.Native(strings.Join(still, ", "))
		hint, hinted := "", ""
		for _, path := range append(slices.Clone(effect.survivors), plan.skipped...) {
			var kind keepKind
			if allAgents {
				kind = r.sharedSlotGitKeep(path)
			} else {
				kind, _ = r.keepReason(path, dirs, name, requested)
			}
			if h, ok := gitKeepHint(kind, path); ok {
				hint, hinted = h, path
				break
			}
		}
		var reason string
		if allAgents {
			reason = hint
			if reason == "" {
				reason = "skill still discoverable afterwards in: " + where
			}
			var held []string
			for _, path := range still {
				if slices.ContainsFunc(unmanaged, func(dir string) bool { return paths.Within(path, dir) }) {
					held = append(held, path)
				}
			}
			if len(held) > 0 {
				reason += ". Read only by disabled agent(s), which --all-agents never touches: " + paths.Native(strings.Join(held, ", ")) +
					". Re-enable those agents or unlink these entries yourself, then retry"
			}
		} else {
			switch {
			case hint != "":
				reason = hint
			case where == "":
				reason = "skill it reads from a location shared with other agents"
			default:
				reason = "skill it reads from a location shared with other agents; it is still served to this agent from: " + where
			}
			var outside []string
			for _, path := range append(slices.Clone(effect.survivors), plan.skipped...) {
				for _, id := range r.readersOutside(paths.Parent(path), requested, false) {
					if !slices.Contains(outside, string(id)) {
						outside = append(outside, string(id))
					}
				}
			}
			if plan.masterKept && len(outside) > 0 {
				reason += ". Also read there by agents not in this request: " + strings.Join(outside, ", ") +
					". Include them in the same request, or delete for every agent (--all-agents, which also unlinks it for them)"
			}
		}
		plan.masterKept = true
		plan.stillReadFrom = still
		refused := verdict{kind: verdictRefused, reason: reason, cause: "git", path: hinted}
		if hint == "" {
			refused.cause = "shared"
			if len(still) > 0 {
				refused.path = still[0]
			}
		}
		return refused
	}

	if sparedAll || plan.masterKept && len(plan.paths) == 0 {
		plan.masterKept = true
		return verdict{kind: verdictKept, held: still}
	}
	plan.masterKept = false
	return verdict{kind: verdictRemoved}
}

// SharedReaders is who else reads path, for a refusal over a shared folder.
func (r Remover) SharedReaders(path string, requested []model.AgentType) []model.RejectedTargetReader {
	readers := []model.RejectedTargetReader{}
	for _, id := range r.readersOutside(path, requested, true) {
		readers = append(readers, model.RejectedTargetReader{Agent: string(id), Managed: r.Managed(id)})
	}
	return readers
}

// refusedError is the one wording of a refusal. rejected are the agents it is
// about; requested are left out of the readers it names.
func (r Remover) refusedError(v verdict, allAgents bool, agent model.AgentType, rejected, requested []model.AgentType) error {
	operation := "remove for this agent alone"
	if allAgents {
		operation = "remove from every agent"
	}
	var readers []model.RejectedTargetReader
	var path *string
	if v.path != "" {
		path = &v.path
		if v.cause == "shared" {
			readers = r.SharedReaders(v.path, requested)
		}
	}
	err := model.Unsupported("Cannot " + operation + " " + v.reason + " for " + string(agent) + " agent")
	for _, id := range rejected {
		err.Rejected = append(err.Rejected, model.RejectedTarget{Agent: string(id), Reason: v.reason,
			Kind: &v.cause, Path: path, Readers: readers})
	}
	return err
}

// ── shape guard ─────────────────────────────────────────────────────────────

// verifyRemovalShape refuses a removal while a Referrer could be the only copy
// of something.
func (r Remover) verifyRemovalShape(name string) error {
	store := MasterStoreDir(r.Scope)
	if store == "" {
		return nil
	}
	safe := sanitize.Name(name)
	master := paths.Join(store, safe)
	sharedDir, slot := "", ""
	if base := r.root(); base != "" {
		sharedDir = paths.Join(base, ".agents/skills")
	} else if home := paths.Home(); home != "" {
		sharedDir = paths.Join(home, ".agents/skills")
	}
	if sharedDir != "" {
		slot = paths.Join(sharedDir, safe)
	}
	var order []string
	writers := map[string][]string{}
	for _, d := range agents.All {
		dir := referrerDir(d.ID, r.Scope)
		if dir == "" {
			continue
		}
		path := paths.Join(dir, safe)
		if writers[path] == nil {
			order = append(order, path)
		}
		writers[path] = append(writers[path], string(d.ID))
	}
	rows := order
	if sharedDir != "" {
		renamed, _ := candidateEntries(sharedDir, name, safe)
		rows = append(rows, slices.DeleteFunc(renamed, func(p string) bool { return slot != "" && paths.Same(p, slot) })...)
	}
	for i, path := range rows {
		shared := i >= len(order) || slot != "" && paths.Same(path, slot)
		agentsOf := writers[path]
		if i >= len(order) {
			agentsOf = writers[slot]
		}
		label, detail := "", ""
		switch shape, _ := ClassifyShape(path, master); {
		case shape == ShapeForkedCopy && shared:
			label = "a forked copy"
			detail = "a real directory sits in the shared slot where a link to the store belongs, and its content may exist nowhere else"
		case shape == ShapeAliasedMaster:
			label = "an aliased master"
			detail = "it IS the master reached through a symlinked parent, so the \"duplicate\" is the only copy"
		default:
			continue
		}
		list := ""
		if len(agentsOf) > 0 {
			list = " (the skills directory of " + strings.Join(agentsOf, ", ") + ")"
		}
		return model.Unsupported("Cannot remove skill '" + name + "': " + label + " at " + paths.Native(path) + list + " — " + detail +
			". Run `aghub-cli repair " + name + "` first; deleting now could destroy content aghub cannot recover.")
	}
	return nil
}

// ── execution ───────────────────────────────────────────────────────────────

type removalOutcome struct {
	plan             removalPlan
	verdict          verdict
	executed, absent bool
	failed           []string
	prune            PruneStatus
}

// removeTree deletes a directory, links unlinked and never followed, stopping at
// the first failure so that no more is lost than has to be.
func removeTree(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		entries, err := paths.ReadDir(path)
		if err != nil {
			return err
		}
		// Its marker last: what a failure leaves still names the skill.
		slices.SortStableFunc(entries, func(a, b os.DirEntry) int {
			return cmp.Compare(strings.Count(a.Name(), "SKILL.md"), strings.Count(b.Name(), "SKILL.md"))
		})
		for _, entry := range entries {
			if err := removeTree(paths.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return os.Remove(path)
}

type removalFailure struct {
	path string
	err  error
}

// undeletable is why some entry of the tree at path would stay, nil if none does.
func undeletable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	var entries []os.DirEntry
	if info.IsDir() && !isLink(path) {
		if entries, err = paths.ReadDir(path); err != nil {
			return err
		}
		for _, entry := range entries {
			if err := undeletable(paths.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return deletable(path, len(entries) > 0)
}

// parked is a folder to delete, moved aside where sweep finds it.
type parked struct{ real, backup, kept string }

func park(path string) (parked, error) {
	p := parked{real: paths.ResolveExisting(path)}
	err := undeletable(path)
	if err == nil {
		p.backup, err = uniqueTempDir(paths.Parent(path), backupPrefix)
	}
	if err != nil {
		return p, err
	}
	p.kept = paths.Join(p.backup, paths.FileName(path))
	if err = os.Rename(path, p.kept); err != nil {
		_ = os.Remove(p.backup)
	}
	return p, err
}

// beforeDrop is where a test makes a folder undeletable after it was parked.
var beforeDrop = func(string) {}

// drop deletes the folder for good, or puts what is left of it back at path.
func (p parked) drop(path string) error {
	// The new name says that it is nobody's copy.
	stage := paths.Join(paths.Parent(p.backup), strings.Replace(paths.FileName(p.backup), backupPrefix, stagePrefix, 1))
	err := os.Rename(p.backup, stage)
	if err != nil {
		stage = p.backup
	} else {
		beforeDrop(stage)
		err = removeTree(stage)
	}
	if err != nil && os.Rename(paths.Join(stage, paths.FileName(p.kept)), path) == nil {
		_ = os.Remove(stage)
	}
	return err
}

// executeRemoval deletes what was planned. Folders go aside before the first
// link is taken: one that cannot be deleted keeps its links, so that the skill,
// its lock entry and the next delete are as before.
func executeRemoval(planned, roots []string) (removed, skipped []string, failed []removalFailure) {
	var stuck, held []string // folders and link targets that have to stay
	aside, leads, texts := map[string]parked{}, map[string]string{}, map[string]string{}
	gone, stays := map[string]bool{}, map[string]bool{}
	fail := func(path string, err error) { failed = append(failed, removalFailure{path, err}) }
	for _, path := range planned {
		if isLink(path) {
			leads[path] = paths.ResolveExisting(path)
			texts[path], _ = os.Readlink(path)
		}
	}
	for _, path := range planned {
		info, err := os.Lstat(path)
		switch {
		case err != nil:
			if !errors.Is(err, fs.ErrNotExist) {
				fail(path, err)
			}
		case leads[path] != "" || !info.IsDir():
		case !containedIn(path, roots, true):
			stays[path] = true
		default:
			p, err := park(path)
			if err != nil {
				stuck = append(stuck, p.real)
				fail(path, err)
				continue
			}
			aside[path] = p
		}
	}
	for _, path := range planned {
		target, link := leads[path]
		info, err := os.Lstat(path)
		if err != nil || !link && info.IsDir() {
			continue
		}
		if link && slices.ContainsFunc(stuck, func(d string) bool { return paths.Within(target, d) }) {
			stays[path] = true
			continue
		}
		if link {
			err = Unlink(path)
		} else {
			err = os.Remove(path)
		}
		if gone[path] = err == nil; err != nil {
			fail(path, err)
			if link {
				held = append(held, target)
			}
		}
	}
	for _, path := range planned {
		p, ok := aside[path]
		if !ok {
			continue
		}
		var err error
		// A link that stayed must keep what it points at.
		if slices.ContainsFunc(held, func(t string) bool { return paths.Within(t, p.real) }) {
			stays[path] = true
			if err = os.Rename(p.kept, path); err == nil {
				_ = os.Remove(p.backup)
			}
		} else if err = p.drop(path); err == nil {
			gone[path] = true
		} else if paths.Exists(path) {
			// It stays, so its links do too, and the next delete finds it by them.
			for link, target := range leads {
				if gone[link] && paths.Within(target, p.real) && createLink(texts[link], target, link) == nil {
					gone[link], stays[link] = false, true
				}
			}
		}
		if err != nil {
			fail(path, err)
		}
	}
	for _, path := range planned {
		if gone[path] {
			removed = append(removed, path)
		}
		if stays[path] {
			skipped = append(skipped, path)
		}
	}
	return removed, skipped, failed
}

// preview reports the plan without touching anything.
func (r Remover) preview(plan removalPlan, v verdict, name string) (removalOutcome, error) {
	if err := r.verifyRemovalShape(name); err != nil {
		return removalOutcome{}, err
	}
	out := removalOutcome{plan: plan, verdict: v}
	if !v.masterKept() {
		out.prune = r.previewPrune(plan.paths)
	}
	return out, nil
}

// settle turns a judged plan into a preview, a refusal or a committed removal.
// The caller holds the mutation lock when executed.
func (r Remover) settle(plan removalPlan, v verdict, executed, allAgents bool, agent model.AgentType, roots []string,
	name string, requested ...model.AgentType) (removalOutcome, error) {
	if executed && v.kind == verdictRefused {
		return removalOutcome{}, r.refusedError(v, allAgents, agent, requested, requested)
	}
	if v.kind == verdictKept || !executed {
		return r.preview(plan, v, name)
	}
	layout := "Copy"
	if plan.symlinks {
		layout = "Symlink"
	}
	r.Log.Debugf("removing skill '%s' (layout=%s, all_agents=%t)", name, layout, allAgents)
	if err := r.verifyRemovalShape(name); err != nil {
		return removalOutcome{}, err
	}
	removed, skipped, failed := executeRemoval(plan.paths, roots)
	for _, path := range skipped {
		r.Log.Warnf("skipped removal of '%s' (outside skills roots, or its directory could not be removed)", paths.Native(path))
	}
	for _, f := range failed {
		r.Log.Warnf("failed removal of '%s': %s", paths.Native(f.path), model.IOMessage(f.err))
	}
	plan.paths = removed
	plan.skipped = append(plan.skipped, skipped...)
	out := removalOutcome{executed: true}
	for _, f := range failed {
		out.failed = append(out.failed, f.path)
	}
	plan.skipped = append(plan.skipped, out.failed...)
	out.plan = plan
	out.prune = PruneScope(r.resources(), r.root())
	if len(failed) > 0 || len(skipped) > 0 {
		out.verdict.kind = verdictPartial
	}
	return out, nil
}

// hasLockEntry: the lock still names a skill that is gone from disk.
func (r Remover) hasLockEntry(name string) bool {
	if root := r.root(); root != "" {
		_, ok := lock.ReadLocal(root).Skills[name]
		return ok
	}
	_, ok := lock.ReadGlobal().Skills[name]
	return ok
}

// noop is the outcome for a skill that is not there.
func (r Remover) noop(name string) removalOutcome {
	v := verdict{kind: verdictAbsent}
	if r.hasLockEntry(name) {
		v.kind = verdictLockOnly
	}
	return removalOutcome{verdict: v, absent: true}
}
