package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
)

// MasterStoreDir is where a scope keeps the one physical copy of each skill, a
// directory no agent reads. "" when there is no home.
func MasterStoreDir(scope model.WriteScope) string {
	base := scope.ProjectRoot
	if base == "" {
		if base = paths.Home(); base == "" {
			return ""
		}
	}
	return paths.Join(base, ".aghub")
}

var errLinkedStore = errors.New("project Master store (.aghub) is a link")

// ensureStoreParent creates the store that holds master without following a
// redirected project one: a cloned repo can point <root>/.aghub anywhere. The
// global ~/.aghub is the user's own and may be a link.
func ensureStoreParent(master string) error {
	parent := paths.Parent(master)
	global := MasterStoreDir(model.WriteScope{})
	linked := func() bool { return (global == "" || !paths.Same(global, parent)) && isLink(parent) }
	if linked() {
		return errLinkedStore
	}
	if err := paths.MkdirAll(parent); err != nil {
		return err
	}
	if linked() {
		return errLinkedStore
	}
	return nil
}

// LinkOutcome is what one link attempt found or did.
type LinkOutcome int

const (
	Created      LinkOutcome = iota // a fresh link
	AlreadyThere                    // a link that already reaches this Master
	Occupied                        // something else holds the slot; never clobbered
)

// Link makes agentDir/name a link to the Master directory master, relative for
// a project (portable) and absolute for the global scope.
func Link(master, agentDir, name string, relative bool) (LinkOutcome, error) {
	if !filepath.IsAbs(master) {
		return 0, fmt.Errorf("junction target must be absolute: %s", paths.Native(master))
	}
	slot := paths.Join(agentDir, name)
	real, err := paths.Canonicalize(master)
	if err != nil {
		real = master
	}
	switch info, err := os.Lstat(slot); {
	case err == nil:
		if isLink(slot) {
			if target, err := paths.Canonicalize(slot); err == nil && paths.Same(target, real) {
				return AlreadyThere, nil
			}
			return Occupied, nil
		}
		// On Windows a junction starts as an empty folder: a run killed there left
		// one. Remove refuses a folder that holds anything.
		if !info.IsDir() || os.Remove(slot) != nil {
			return Occupied, nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		return 0, errors.New(model.IOMessage(err))
	}
	if err := paths.MkdirAll(agentDir); err != nil {
		return 0, errors.New(model.IOMessage(err))
	}
	requested := master
	if relative {
		requested = relativePath(agentDir, master)
	}
	if err := createLink(requested, master, slot); err != nil {
		return 0, fmt.Errorf("could not link %s -> %s: %s", paths.Native(slot), paths.Native(requested), model.IOMessage(err))
	}
	return Created, nil
}

// relativePath is what a link inside fromDir stores to reach to, compared by
// name only, as the Rust build does.
func relativePath(fromDir, to string) string {
	from, dest := paths.Components(fromDir), paths.Components(to)
	common := 0
	for common < len(from) && common < len(dest) && from[common] == dest[common] {
		common++
	}
	if common == 0 {
		return to
	}
	var parts []string
	for range from[common:] {
		parts = append(parts, "..")
	}
	parts = append(parts, dest[common:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, string(os.PathSeparator))
}

type installReport struct {
	// Referrer directories, by what happened to each.
	linked, present, conflicts []string
	failed                     map[string]error
	// createdMaster: this call claimed the Master folder and copied into it.
	createdMaster bool
}

// installUniversal has fill make the Master master unless it is there, then links
// it into every dir.
func installUniversal(fill func(stage string) error, master string, dirs []string, relative bool) (installReport, error) {
	report := installReport{failed: map[string]error{}}
	if !filepath.IsAbs(master) {
		return report, fmt.Errorf("junction target must be absolute: %s", paths.Native(master))
	}
	if err := ensureStoreParent(master); err != nil {
		return report, errors.New(model.IOMessage(err))
	}
	// createdMaster only for a Master this call made: a rollback must never
	// remove someone else's.
	switch _, err := os.Lstat(master); {
	case errors.Is(err, fs.ErrNotExist):
		if err := stageMaster(master, fill); err != nil {
			return report, errors.New(model.IOMessage(err))
		}
		report.createdMaster = true
	case err != nil:
		return report, errors.New(model.IOMessage(err))
	}
	name := paths.FileName(master)
	for _, dir := range dirs {
		outcome, err := Link(master, dir, name, relative)
		switch {
		case err != nil:
			report.failed[dir] = err
		case outcome == Created:
			report.linked = append(report.linked, dir)
		case outcome == AlreadyThere:
			report.present = append(report.present, dir)
		default:
			report.conflicts = append(report.conflicts, dir)
		}
	}
	return report, nil
}

// copyOf fills a Master with the skill folder source.
func copyOf(source string) func(string) error {
	return func(stage string) error { return copyTree(source, stage) }
}

// beforeMaster is where a test stops a run whose Master is not in place yet.
var beforeMaster = func(stage string) {}

// stageMaster is the one way a Master is made: fill writes it into a folder
// beside master, which is renamed into place whole. A process killed before that
// leaves nothing that blocks a retry, and sweep removes the folder.
func stageMaster(master string, fill func(stage string) error) error {
	stage, err := uniqueTempDir(paths.Parent(master), ".aghub-stage")
	if err != nil {
		return err
	}
	if err = fill(stage); err == nil {
		beforeMaster(stage)
		// Fails, rather than replaces, when a folder took the name meanwhile.
		err = os.Rename(stage, master)
	}
	if err != nil {
		_ = paths.RemoveDirAll(stage)
	}
	return err
}

// copyTree copies a skill source into a Master as npx does: links and the npx
// exclusions are left out, permissions are kept.
func copyTree(from, to string) error {
	if err := paths.MkdirAll(to); err != nil {
		return err
	}
	entries, err := paths.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		source := paths.Join(from, entry.Name())
		if isLink(source) || skill.ExcludedFromMaster(strings.ToValidUTF8(entry.Name(), "\uFFFD"), entry.IsDir()) {
			continue
		}
		target := paths.Join(to, entry.Name())
		switch {
		case entry.IsDir():
			err = copyTree(source, target)
		case entry.Type().IsRegular():
			err = atomicfile.Copy(source, target)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SharedWith lists the other agents whose Referrer directory is agent's at this
// scope: granting there grants to all of them.
func SharedWith(agent model.AgentType, scope model.WriteScope) []model.AgentType {
	dir := referrerDir(agent, scope)
	if dir == "" {
		return []model.AgentType{}
	}
	return agents.SharedWith(agent, dir, scope.ProjectRoot, resourceScope(scope))
}

// referrerDir is where agent's link to a skill goes, "" when it cannot hold
// skills at this scope.
func referrerDir(agent model.AgentType, scope model.WriteScope) string {
	return agents.Get(agent).SkillWritePath(scope.ProjectRoot, resourceScope(scope))
}

func resourceScope(scope model.WriteScope) model.ResourceScope {
	if scope.ProjectRoot == "" {
		return model.GlobalOnly
	}
	return model.ProjectOnly
}
