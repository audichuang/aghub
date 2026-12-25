package skills

import (
	"fmt"
	"os"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// renameFiles moves what carries the old name of current, whose marker is at
// path, and returns where the marker is now.
func (m Mutation) renameFiles(path string, current model.Skill, renamed string) (string, error) {
	old, fresh := sanitize.Name(current.Name), sanitize.Name(renamed)
	// "My Skill" to "my-skill" moves nothing; Rust takes its own folder for
	// somebody else's and answers RESOURCE_EXISTS.
	if old == fresh {
		return path, nil
	}
	parent, leaf := paths.Parent(path), paths.FileName(path)
	above, folder := paths.Parent(parent), paths.FileName(parent)
	switch {
	case folder == old:
		moved := paths.Join(above, fresh)
		if err := m.renameMaster(parent, moved, old, fresh, current.CanonicalPath != nil); err != nil {
			return "", err
		}
		return paths.Join(moved, leaf), nil
	case leaf == old+".md":
		moved := paths.Join(parent, fresh+".md")
		if err := os.Rename(path, moved); err != nil {
			return "", model.IOError(fmt.Errorf("Failed to rename skill file '%s' -> '%s': %s", paths.Native(path), paths.Native(moved), model.IOMessage(err)))
		}
		return moved, nil
	}
	return path, nil
}

// renameMaster renames a skill folder and, for a linked skill, repoints every
// agent's link to it. A failed repoint puts the folder and the links back.
func (m Mutation) renameMaster(from, to, old, fresh string, linked bool) error {
	var referrers []string
	if linked {
		// Found before the rename: the links resolve through the old folder.
		real, err := paths.Canonicalize(from)
		if err != nil {
			return model.IOError(fmt.Errorf("Failed to resolve skill master '%s': %s", from, model.IOMessage(err)))
		}
		for _, dir := range AgentSkillDirs(m.Scope) {
			link := paths.Join(dir, old)
			if target, err := paths.Canonicalize(link); isLink(link) && err == nil && paths.Same(target, real) {
				referrers = append(referrers, dir)
			}
		}
	}
	// Never onto an existing folder: an empty one would be replaced silently.
	if paths.Exists(to) {
		return model.ResourceExists("skill", fresh)
	}
	if err := os.Rename(from, to); err != nil {
		return model.IOError(fmt.Errorf("Failed to rename skill directory '%s' -> '%s': %s", from, to, model.IOMessage(err)))
	}
	if !linked {
		return nil
	}
	relative := m.Scope.ProjectRoot != ""
	// A relative link needs the Master spelled as the agents' folders are: in a
	// project reached through a link, from is the resolved path, and Rust's link
	// between the two spellings leads nowhere.
	spelled := func(master string) string {
		above, folder := paths.Parent(master), paths.FileName(master)
		store := MasterStoreDir(m.Scope)
		a, errA := paths.Canonicalize(store)
		b, errB := paths.Canonicalize(above)
		if store != "" && errA == nil && errB == nil && paths.Same(a, b) {
			return paths.Join(store, folder)
		}
		return master
	}
	relink := func() error {
		for _, dir := range referrers {
			if link := paths.Join(dir, old); isLink(link) {
				if err := Unlink(link); err != nil {
					return fmt.Errorf("Failed to unlink stale link '%s': %s", paths.Native(link), model.IOMessage(err))
				}
			}
		}
		return linkAll(spelled(to), referrers, relative)
	}
	failure := relink()
	if failure == nil {
		return nil
	}
	if err := os.Rename(to, from); err != nil {
		return model.IOError(fmt.Errorf("skill relink failed (IO error: %s) and rollback also failed (%s); "+
			"original contents retained at %s; move them back to %s to recover", failure, model.IOMessage(err), paths.Native(to), paths.Native(from)))
	}
	broken := func(err string, link string) error {
		return model.IOError(fmt.Errorf("skill relink failed (IO error: %s) and rollback also failed (%s); "+
			"remove the broken link %s and retry", failure, err, paths.Native(link)))
	}
	for _, dir := range referrers {
		if link := paths.Join(dir, fresh); isLink(link) {
			if err := Unlink(link); err != nil {
				return broken(model.IOMessage(err), link)
			}
		}
	}
	if err := linkAll(spelled(from), referrers, relative); err != nil {
		return broken(err.Error(), from)
	}
	return model.IOError(failure)
}

// linkAll links master into every dir, and says which ones could not be.
func linkAll(master string, dirs []string, relative bool) error {
	name := paths.FileName(master)
	var occupied, failed []string
	for _, dir := range dirs {
		switch outcome, err := Link(master, dir, name, relative); {
		case err != nil:
			failed = append(failed, paths.Native(paths.Join(dir, name))+" ("+err.Error()+")")
		case outcome == Occupied:
			occupied = append(occupied, paths.Native(paths.Join(dir, name))+" (occupied)")
		}
	}
	blocked := append(occupied, failed...)
	if len(blocked) == 0 {
		return nil
	}
	return fmt.Errorf("could not re-point %d skill referrer(s) at the renamed master: %s",
		len(blocked), strings.Join(blocked, ", "))
}
