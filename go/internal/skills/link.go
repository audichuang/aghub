package skills

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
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
	parent, _ := splitLeaf(master)
	global := MasterStoreDir(model.WriteScope{})
	linked := func() bool { return (global == "" || !samePath(global, parent)) && isLink(trimSeparators(parent)) }
	if linked() {
		return errLinkedStore
	}
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return err
	}
	if linked() {
		return errLinkedStore
	}
	return nil
}

func samePath(a, b string) bool {
	rest, ok := stripPrefix(a, b)
	return ok && rest == ""
}

func trimSeparators(path string) string {
	if trimmed := strings.TrimRight(path, "/"+string(os.PathSeparator)); trimmed != "" {
		return trimmed
	}
	return path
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
		return 0, fmt.Errorf("junction target must be absolute: %s", master)
	}
	slot := paths.Join(agentDir, name)
	real, err := canonical(master)
	if err != nil {
		real = master
	}
	switch _, err := os.Lstat(slot); {
	case err == nil:
		if isLink(slot) {
			if target, err := canonical(slot); err == nil && samePath(target, real) {
				return AlreadyThere, nil
			}
		}
		return Occupied, nil
	case !errors.Is(err, fs.ErrNotExist):
		return 0, errors.New(model.IOMessage(err))
	}
	if err := os.MkdirAll(agentDir, 0o777); err != nil {
		return 0, errors.New(model.IOMessage(err))
	}
	requested := master
	if relative {
		requested = relativePath(agentDir, master)
	}
	if err := createLink(requested, master, slot); err != nil {
		return 0, fmt.Errorf("could not link %s -> %s: %s", slot, requested, model.IOMessage(err))
	}
	return Created, nil
}

// relativePath is what a link inside fromDir stores to reach to, compared by
// name only, as the Rust build does.
func relativePath(fromDir, to string) string {
	from, dest := components(fromDir), components(to)
	common := 0
	for common < len(from) && common < len(dest) && from[common].name == dest[common].name {
		common++
	}
	if common == 0 {
		return to
	}
	var parts []string
	for range from[common:] {
		parts = append(parts, "..")
	}
	for _, c := range dest[common:] {
		parts = append(parts, c.name)
	}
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

// installUniversal copies source into the Master master unless it is there, then
// links it into every dir.
func installUniversal(source, master string, dirs []string, relative bool) (installReport, error) {
	report := installReport{failed: map[string]error{}}
	if !filepath.IsAbs(master) {
		return report, fmt.Errorf("junction target must be absolute: %s", master)
	}
	if err := ensureStoreParent(master); err != nil {
		return report, errors.New(model.IOMessage(err))
	}
	// An atomic claim: a rollback must never remove a Master someone else made.
	switch err := os.Mkdir(master, 0o777); {
	case err == nil:
		report.createdMaster = true
		if err := copyTree(source, master); err != nil {
			// A partial Master would be taken as complete by every retry.
			os.RemoveAll(master)
			return report, errors.New(model.IOMessage(err))
		}
	case !errors.Is(err, fs.ErrExist):
		return report, errors.New(model.IOMessage(err))
	}
	_, name := splitLeaf(master)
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

// copyTree copies a skill source into a Master as npx does: links and the npx
// exclusions are left out, permissions are kept.
func copyTree(from, to string) error {
	if err := os.MkdirAll(to, 0o777); err != nil {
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
			err = copyFile(source, target)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return out.Close()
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
