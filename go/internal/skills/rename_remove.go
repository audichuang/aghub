package skills

// The exhaustive removal of a renamed skill's old name. Only what a rename
// needs: every agent, no single-agent keep rules.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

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
	parent, _ := splitLeaf(dir)
	// Without a repository above, decided without git, so that a missing
	// binary refuses nothing.
	inRepository := false
	for at := parent; at != ""; {
		if paths.Exists(paths.Join(at, ".git")) {
			inRepository = true
			break
		}
		next, _ := splitLeaf(at)
		if next == at {
			break
		}
		at = next
	}
	if !inRepository {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", parent, "ls-files", "--error-unmatch", "--", dir)
	cmd.WaitDelay = time.Second
	// Inherited variables would make git answer for another repository.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
			"GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE"}, name)
	})
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return dir + " is tracked by git, so deleting it is refused; keep authoring it there, or untrack it deliberately with `git rm -r --cached " +
			dir + "` (and commit that), then delete again"
	case errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil:
		return ""
	}
	return "could not tell whether git tracks " + dir + " (git missing, unusable repository or timed out), so deleting it is refused; " +
		"fix git for that repository and delete again, or remove the directory yourself"
}

const gitProbeTimeout = 10 * time.Second

// chainPasses reports whether link, or its chain of targets, steps on one of links.
func chainPasses(link string, links []string) bool {
	var wanted []string
	for _, l := range links {
		wanted = append(wanted, entryIdentity(l))
	}
	if len(wanted) == 0 {
		return false
	}
	for hop, i := link, 0; i <= 40; i++ {
		if slices.Contains(wanted, entryIdentity(hop)) {
			return true
		}
		target, err := os.Readlink(hop)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(target) {
			parent, _ := splitLeaf(hop)
			target = paths.Join(parent, target)
		}
		hop = target
	}
	return false
}

// removeOld removes every copy of name and then its stored Master.
func (m Mutation) removeOld(name string, dirs []string) error {
	safe, root := sanitize.Name(name), m.Scope.ProjectRoot
	roots := allowedRoots(dirs, root)
	unmanaged := unmanagedDirs(dirs, root)
	incompleteMessage := "Cannot finish renaming '" + name + "': a skills directory could not be listed completely, so the old name " +
		"cannot be removed everywhere."

	var plan []string
	for _, dir := range dirs {
		if slices.Contains(unmanaged, dir) {
			continue
		}
		found, incomplete := removalEntries(dir, name, safe)
		if incomplete {
			return errors.New(incompleteMessage)
		}
		for _, entry := range found {
			if !paths.Exists(entry) || slices.Contains(plan, entry) {
				continue
			}
			if hint := gitKeeps(entry, root); hint != "" {
				m.Log.Warnf("%s", hint)
			} else if real, err := canonical(entry); err == nil && underAny(real, roots) {
				plan = append(plan, entry)
			}
		}
	}
	if err := m.removePaths("partial removal failure for old skill", name, plan, roots); err != nil {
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
	real, err := canonical(master)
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
			resolved, err := canonical(entry)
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
	return m.removePaths("old Master removal failed for", name, plan, roots)
}

// removePaths removes links before what they point at, and keeps whichever half
// of a pair would be left dangling or unreadable by a failure.
func (m Mutation) removePaths(warning, name string, plan []string, roots []string) error {
	var failures, failedDirs, stuckTargets []string
	under := func(path string, dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return within(path, d) })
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
			if slices.ContainsFunc(stuckTargets, func(t string) bool { return within(t, resolved) }) || !strictlyContained(path, roots) {
				continue
			}
			if err := os.RemoveAll(path); err != nil {
				failedDirs = append(failedDirs, paths.ResolveExisting(path))
				fail(path, err)
			}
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
