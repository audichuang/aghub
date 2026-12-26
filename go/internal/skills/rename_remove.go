package skills

// The exhaustive removal of a renamed skill's old name. Only what a rename
// needs: every agent, no single-agent keep rules.

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// removalEntries is every folder in dir a removal of name must consider: the
// name's own slot and whatever discovery reads as that skill. incomplete says
// the listing may be short.
func removalEntries(dir, name, safe string) (found []string, incomplete bool) {
	found = []string{paths.Join(dir, safe)}
	var walk func(string)
	walk = func(dir string) {
		entries, err := paths.ReadDir(dir)
		if err != nil && !absent(err) {
			incomplete = true
		}
		for _, entry := range entries {
			if leftDir.MatchString(entry.Name()) {
				continue
			}
			path := paths.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil {
				incomplete = incomplete || !errors.Is(err, fs.ErrNotExist)
				continue
			}
			if !info.IsDir() {
				continue
			}
			if rootMarker(path) == markerAbsent {
				walk(path)
				continue
			}
			switch parsed, err := skill.ParseSkillDir(path); {
			case err != nil:
				if _, unreadable := readFailure(err); !unreadable {
					walk(path)
				}
			case parsed.Name == name && !slices.Contains(found, path):
				found = append(found, path)
			}
		}
	}
	walk(dir)
	return found, incomplete
}

// anyEntries is every path under dir plus its own slot for name, so that a link
// whose target does not parse is still seen. Links are listed, not followed.
func anyEntries(dir, safe string) (out []string, incomplete bool) {
	var walk func(string)
	walk = func(dir string) {
		entries, err := paths.ReadDir(dir)
		if err != nil {
			incomplete = incomplete || !absent(err)
		}
		for _, entry := range entries {
			if leftDir.MatchString(entry.Name()) {
				continue
			}
			path := paths.Join(dir, entry.Name())
			out = append(out, path)
			switch info, err := os.Lstat(path); {
			case err != nil:
				incomplete = incomplete || !errors.Is(err, fs.ErrNotExist)
			case info.IsDir() && !isLink(path):
				walk(path)
			}
		}
	}
	walk(dir)
	if slot := paths.Join(dir, safe); !slices.Contains(out, slot) {
		out = append(out, slot)
	}
	return out, incomplete
}

// unmanagedDirs are those only disabled agents read; a sweep never touches them.
func unmanagedDirs(dirs []string, root string) []string {
	disabled, _, err := settings.ReadDisabled()
	if err != nil || len(disabled) == 0 {
		return nil
	}
	var managed []string
	for _, d := range agents.All {
		if slices.Contains(disabled, d.ID) {
			continue
		}
		managed = append(managed, d.SkillReadPaths("", model.GlobalOnly)...)
		if root != "" {
			managed = append(managed, d.SkillReadPaths(root, model.ProjectOnly)...)
		}
	}
	return slices.DeleteFunc(slices.Clone(dirs), func(d string) bool { return slices.Contains(managed, d) })
}

// gitKeeps says why a real directory in a shared root is authored source that
// must not be deleted, "" when it is not.
func gitKeeps(dir, root string) string {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || isLink(dir) || !strictlyContained(dir, allowedRoots(nil, root)) {
		return ""
	}
	switch gitTracked(dir) {
	case gitYes:
		return untrackHint(dir)
	case gitNo:
		return ""
	}
	return gitUndecidedHint(dir)
}

// oldEntries is what a rename of name takes out of dirs, and why it keeps the
// others.
func (m Mutation) oldEntries(name string, dirs []string) (plan, hints []string, err error) {
	safe, root := sanitize.Name(name), m.Scope.ProjectRoot
	roots := allowedRoots(dirs, root)
	unmanaged := unmanagedDirs(dirs, root)
	for _, dir := range dirs {
		if slices.Contains(unmanaged, dir) {
			continue
		}
		found, incomplete := removalEntries(dir, name, safe)
		if incomplete {
			return nil, nil, errors.New("Cannot finish renaming '" + name + "': a skills directory could not be listed completely, so the old name " +
				"cannot be removed everywhere.")
		}
		for _, entry := range found {
			if !paths.Exists(entry) || slices.Contains(plan, entry) {
				continue
			}
			if hint := gitKeeps(entry, root); hint != "" {
				hints = append(hints, hint)
			} else if real, err := paths.Canonicalize(entry); err == nil && underAny(real, roots) {
				plan = append(plan, entry)
			}
		}
	}
	return plan, hints, nil
}

// RenameDrops are the folders whose content a rename of name deletes: what the
// agents list, every other copy that removeOld finds, and the Master.
func (m Mutation) RenameDrops(name string, holders []Holder) ([]string, error) {
	plan, _, err := m.oldEntries(name, AgentSkillDirs(m.Scope))
	if err != nil {
		return nil, err
	}
	if store := MasterStoreDir(m.Scope); store != "" {
		plan = append(plan, paths.Join(store, sanitize.Name(name)))
	}
	// Of a link only the link goes.
	plan = slices.DeleteFunc(plan, func(path string) bool { return isLink(path) || !paths.Exists(path) })
	var out []string
	for _, path := range append(installedRoots(holders, name), plan...) {
		if real := paths.ResolveExisting(path); !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out, nil
}

// removeOld takes away every copy of name and then its stored Master, folders
// into s.
func (m Mutation) removeOld(name string, dirs []string, s *snapshot) error {
	safe, root := sanitize.Name(name), m.Scope.ProjectRoot
	roots := allowedRoots(dirs, root)
	unmanaged := unmanagedDirs(dirs, root)
	plan, hints, err := m.oldEntries(name, dirs)
	if err != nil {
		return err
	}
	for _, hint := range hints {
		m.Log.Warnf("%s", hint)
	}
	if err := m.removePaths("partial removal failure for old skill", name, plan, roots, s); err != nil {
		return err
	}

	// The sweep above covers agent directories only. The Master stays while a
	// link this sweep does not take still reaches it.
	store := MasterStoreDir(m.Scope)
	if store == "" {
		return nil
	}
	master := paths.Join(store, safe)
	if info, err := os.Lstat(master); err != nil || !info.IsDir() || isLink(master) {
		return nil
	}
	real, err := paths.Canonicalize(master)
	if err != nil {
		real = ""
	}
	plan = nil
	var holders []string
	kept := false
	for _, dir := range dirs {
		named, _ := removalEntries(dir, name, safe)
		entries, incomplete := anyEntries(dir, safe)
		if incomplete {
			return errors.New("Cannot finish renaming '" + name + "': the old copy in the skill store could not be checked completely.")
		}
		targeted := !slices.Contains(unmanaged, dir)
		for _, entry := range entries {
			if _, err := os.Lstat(entry); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				kept = true
				continue
			}
			resolved, err := paths.Canonicalize(entry)
			switch {
			case err != nil:
				// A dangling link has no identity, so only one this removal
				// names may go.
				if targeted && isLink(entry) && slices.Contains(named, entry) {
					plan = append(plan, entry)
				}
				kept = kept || !errors.Is(err, fs.ErrNotExist)
			case resolved != real:
			case !targeted:
				kept = true
				holders = append(holders, entry)
			case isLink(entry):
				plan = append(plan, entry)
			}
		}
	}
	if slices.ContainsFunc(holders, func(h string) bool { return chainPasses(h, plan) }) {
		plan = nil
		kept = true
	}
	if !kept && real != "" && underAny(real, roots) {
		plan = append(plan, master)
	}
	return m.removePaths("old Master removal failed for", name, plan, roots, s)
}

// removePaths removes links before what they point at, and keeps whichever half
// of a pair would be left dangling or unreadable by a failure.
func (m Mutation) removePaths(warning, name string, plan []string, roots []string, s *snapshot) error {
	var failures, failedDirs, stuckTargets []string
	under := func(path string, dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return paths.Within(path, d) })
	}
	fail := func(path string, err error) { failures = append(failures, path+": "+model.IOMessage(err)) }
	for _, path := range plan {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		switch {
		case err != nil:
			fail(path, err)
		case isLink(path):
			if len(failedDirs) > 0 && under(paths.ResolveExisting(path), failedDirs) {
				continue
			}
			if err := Unlink(path); err != nil {
				stuckTargets = append(stuckTargets, paths.ResolveExisting(path))
				fail(path, err)
			}
		case info.IsDir():
			resolved := paths.ResolveExisting(path)
			if slices.ContainsFunc(stuckTargets, func(t string) bool { return paths.Within(t, resolved) }) || !strictlyContained(path, roots) {
				continue
			}
			p, err := moveAside(path)
			if err != nil {
				failedDirs = append(failedDirs, resolved)
				fail(path, err)
				continue
			}
			s.aside = append(s.aside, p)
		default:
			if err := os.Remove(path); err != nil {
				fail(path, err)
			}
		}
	}
	if len(failures) == 0 {
		return nil
	}
	m.Log.Warnf("rename: %s '%s': %s", warning, name, strings.Join(failures, "; "))
	return errors.New("Partial removal failure removing old skill '" + name + "'")
}
