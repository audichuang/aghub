package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// linkedStore reports a project store that redirects elsewhere.
func linkedStore(scope model.WriteScope) bool {
	return scope.ProjectRoot != "" && isLink(paths.Join(scope.ProjectRoot, ".aghub"))
}

func (m Mutation) lockFor(op string) (*lock.Guard, error) {
	if m.Scope.ProjectRoot != "" {
		return lock.Acquire(op, lock.Project(m.Scope.ProjectRoot))
	}
	return lock.Acquire(op, lock.Global)
}

// Holder is what one managed agent reads in the scope being written.
type Holder struct {
	Agent  model.AgentType
	Skills []model.Skill
}

// CodeSourceChanged says the lock entry moved while the source was fetched.
const CodeSourceChanged = "SKILL_SOURCE_CHANGED_DURING_FETCH"

// CodeRenamedInSource says the upstream skill now has another name.
const CodeRenamedInSource = "SKILL_RENAMED_IN_SOURCE"

// ResyncError is why installed content was not replaced.
type ResyncError struct {
	Code, Message string
	// NewName is set for CodeRenamedInSource.
	NewName string
	// For CodeLocallyEdited: Uncompared is why nobody can tell, "" for an edit,
	// and Judged what would have replaced it.
	Uncompared string
	Judged     map[string]string
}

func (e *ResyncError) Error() string { return e.Message }

// Retryable reports lock contention, which the same request survives.
func (e *ResyncError) Retryable() bool { return e.Code == model.CodeMutationLockBusy }

func resyncError(code, message string) *ResyncError {
	return &ResyncError{Code: code, Message: message}
}

func hashFailed(detail string) error {
	return resyncError("SKILL_SYNC_ERROR", "failed to hash fetched skill: "+detail)
}

func parseFailed(detail string) error {
	return resyncError("SKILL_PARSE_FAILED", "failed to parse fetched skill: "+detail)
}

// lockBusy is a failure to take the mutation lock.
func lockBusy(err error) *ResyncError {
	var own *lock.Error
	if errors.As(err, &own) {
		code := model.CodeIO
		if own.Kind == lock.KindWouldBlock {
			code = model.CodeMutationLockBusy
		}
		return resyncError(code, own.Msg)
	}
	return resyncError(model.CodeIO, model.IOMessage(err))
}

// RegularMarker refuses a root SKILL.md that is not a regular file: the copier
// leaves links out, so the Master would land without it.
func RegularMarker(skillFile string) error {
	info, err := os.Lstat(skillFile)
	switch {
	case err != nil:
		return errors.New("the skill's SKILL.md could not be read: " + model.IOMessage(err))
	case !info.Mode().IsRegular():
		return errors.New("the skill's SKILL.md is not a regular file (a symbolic link or a special file); " +
			"a Master copies regular files only, so the skill was refused and nothing was written")
	}
	return nil
}

// installedRoots are the folders the agents read the skill name from.
func installedRoots(holders []Holder, name string) []string {
	var roots []string
	for _, h := range holders {
		for _, s := range h.Skills {
			if root := Root(s); s.Name == name && root != "" && !slices.Contains(roots, root) {
				roots = append(roots, root)
			}
		}
	}
	return roots
}

// storedMaster is the resolved Master of name, "" when the store holds none.
func storedMaster(name string, scope model.WriteScope) (string, error) {
	store := MasterStoreDir(scope)
	if store == "" {
		return "", nil
	}
	master := paths.Join(store, sanitize.Name(name))
	info, err := os.Lstat(master)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", hashFailed(model.IOMessage(err))
	case !info.IsDir() || isLink(master):
		return "", resyncError("SKILL_UPDATE_CONFLICT", "Master must be a real directory")
	}
	parsed, err := skill.Parse(paths.Join(master, "SKILL.md"))
	if err != nil {
		return "", parseFailed(err.Error())
	}
	if parsed.Name != name {
		return "", resyncError("SKILL_UPDATE_CONFLICT", "Master belongs to a different skill")
	}
	real, err := paths.Canonicalize(master)
	if err != nil {
		return "", hashFailed(model.IOMessage(err))
	}
	return real, nil
}

// ResyncTargets are the folders an update of name replaces: every installed copy
// and the stored Master, whoever can read it.
func ResyncTargets(holders []Holder, name string, scope model.WriteScope) ([]string, error) {
	targets := installedRoots(holders, name)
	master, err := storedMaster(name, scope)
	if err != nil {
		return nil, err
	}
	if master != "" && !slices.Contains(targets, master) {
		targets = append(targets, master)
	}
	return targets, nil
}

// AgentSkillDirs is every directory any agent reads skills from in the scope.
func AgentSkillDirs(scope model.WriteScope) []string {
	var dirs []string
	for _, d := range agents.All {
		for _, dir := range d.SkillReadPaths(scope.ProjectRoot, resourceScope(scope)) {
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

// strictlyContained reports whether target resolves below one of the resolved
// roots, and is none of them.
func strictlyContained(target string, roots []string) bool {
	real, err := paths.Canonicalize(target)
	return err == nil && !slices.Contains(roots, real) && underAny(real, roots)
}

func underAny(path string, roots []string) bool {
	return slices.ContainsFunc(roots, func(root string) bool { return paths.Within(path, root) })
}

// assertTargets refuses a target outside every skill directory.
func assertTargets(targets []string, scope model.WriteScope) error {
	roots := allowedRoots(AgentSkillDirs(scope), scope.ProjectRoot)
	for _, target := range targets {
		if strictlyContained(target, roots) {
			continue
		}
		if !paths.Exists(target) {
			if real, err := paths.Canonicalize(paths.Parent(target)); err == nil && underAny(real, roots) {
				continue
			}
		}
		return resyncError("SKILL_TARGET_OUT_OF_TREE", "target is not a skill directory under allowed skill roots: "+paths.Native(target))
	}
	return nil
}

// storeSkills lists the Master store, leaving out aghub's dot-named bookkeeping.
func storeSkills(store string) ([]model.Skill, error) {
	w := walker{}
	w.dir(store)
	if w.failure != nil {
		return nil, w.failure
	}
	return slices.DeleteFunc(w.skills, func(s model.Skill) bool {
		rest, ok := paths.StripPrefix(Root(model.Skill{SourcePath: s.SourcePath}), store)
		return ok && strings.HasPrefix(rest, ".")
	}), nil
}

// refuseConflictingCopy keeps an update of a shared Master from overwriting a
// real copy of unknown history that differs from it.
func refuseConflictingCopy(name string, scope model.WriteScope, holders []Holder) error {
	store := MasterStoreDir(scope)
	if store == "" {
		return nil
	}
	real, err := paths.Canonicalize(store)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return hashFailed("failed to resolve Master store: " + model.IOMessage(err))
	}
	stored, err := storeSkills(real)
	if err != nil {
		return hashFailed("failed to inspect Master store: " + model.IOMessage(err))
	}
	var masters []string
	for _, s := range stored {
		if s.Name != name {
			continue
		}
		master, err := paths.Canonicalize(Root(s))
		if err != nil {
			return hashFailed("failed to resolve Master: " + model.IOMessage(err))
		}
		masters = append(masters, master)
	}
	if len(masters) > 1 {
		return resyncError("SKILL_UPDATE_CONFLICT", "skill has multiple Master copies in its store")
	}
	if len(masters) == 0 {
		return nil
	}
	// Compared as the copier carries it: another copier may keep what ours drops.
	want := ""
	for _, h := range holders {
		for _, s := range h.Skills {
			if s.Name != name || s.CanonicalPath != nil || Root(s) == "" {
				continue
			}
			root, err := paths.Canonicalize(Root(s))
			if err != nil {
				return hashFailed("failed to resolve installed copy: " + model.IOMessage(err))
			}
			if root == masters[0] {
				continue
			}
			if want == "" { // only now: a Master alone need not be hashable
				if want, err = skill.ComparisonHash(masters[0]); err != nil {
					return hashFailed("failed to hash Master: " + err.Error())
				}
			}
			got, err := skill.ComparisonHash(root)
			if err != nil {
				return hashFailed("failed to hash installed copy " + paths.Native(root) + ": " + err.Error())
			}
			if got != want {
				return resyncError("SKILL_UPDATE_CONFLICT", "skill has a different installed copy alongside its Master: "+paths.Native(root))
			}
		}
	}
	return nil
}

// updateLockHash re-stamps the entry after its content was replaced, installed
// being the hash of what was written when it is not that of the source. A nil
// refCommit clears the recorded one, which no longer describes the content.
func updateLockHash(name string, scope model.WriteScope, hash, installed string, refCommit *string) error {
	label, found := "global", false
	var err error
	if scope.ProjectRoot == "" {
		err = lock.ModifyGlobal(func(f *lock.GlobalFile) {
			var e lock.GlobalEntry
			if e, found = f.Skills[name]; found {
				e.ApplyContentHash(hash, lock.Now())
				e.RefCommit = refCommit
				e.Extra = withInstalledHash(e.Extra, hash, installed)
				f.Skills[name] = e
			}
		})
	} else {
		label = "project"
		err = lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
			var e lock.LocalEntry
			if e, found = f.Skills[name]; found {
				e.ApplyComputedHash(hash)
				e.RefCommit = refCommit
				e.Extra = withInstalledHash(e.Extra, hash, installed)
				f.Skills[name] = e
			}
		})
	}
	switch {
	case err != nil:
		return errors.New("Failed to update " + label + " lock: " + err.Error())
	case !found:
		return errors.New("skill is not in " + label + " lock")
	}
	return nil
}

// Resync replaces what is installed of a locked skill with fetched content.
type Resync struct {
	Name, SourceDir string
	RefCommit       *string
	// Unchanged refuses, under the mutation lock, an entry that moved since the
	// read that chose what was fetched.
	Unchanged func() error
	// Scan reads what every managed agent holds in the scope.
	Scan func() []Holder
	// Recorded is the source's folder at the lock's commit, "" when unknown. With
	// Ask a skill that only it can tell about is refused with ErrEditUnproven.
	Recorded string
	Ask      bool
}

// checkResync is every refusal of a resync of name to source but those the user
// can say yes to. It gives what the resync replaces, and the name and hash of source.
func (m Mutation) checkResync(name, source string, holders []Holder, unchanged func() error) (targets []string, declared, hash string, err error) {
	refuse := func(err error) ([]string, string, string, error) { return nil, "", "", err }
	if err := RegularMarker(paths.Join(source, "SKILL.md")); err != nil {
		return refuse(parseFailed(err.Error()))
	}
	if linkedStore(m.Scope) {
		return refuse(resyncError("SKILL_TARGET_OUT_OF_TREE", errLinkedStore.Error()))
	}
	if targets, err = ResyncTargets(holders, name, m.Scope); err != nil {
		return refuse(err)
	}
	if len(targets) == 0 {
		return refuse(resyncError("SKILL_NOT_INSTALLED", "skill is locked but no installed copy was found"))
	}
	if err := unchanged(); err != nil {
		return refuse(resyncError(CodeSourceChanged, err.Error()))
	}
	parsed, err := skill.Parse(paths.Join(source, "SKILL.md"))
	if err != nil {
		return refuse(parseFailed(err.Error()))
	}
	// A skill renamed here is updated by the source's name for it.
	if parsed.Name != name && parsed.Name != UpstreamName(name, m.Scope) {
		return refuse(&ResyncError{Code: CodeRenamedInSource, Message: "source skill was renamed to '" + parsed.Name + "'", NewName: parsed.Name})
	}
	if hash, err = skill.FolderHash(source); err != nil {
		return refuse(hashFailed(err.Error()))
	}
	if err := refuseConflictingCopy(name, m.Scope, holders); err != nil {
		return refuse(err)
	}
	return targets, parsed.Name, hash, assertTargets(targets, m.Scope)
}

// Resync swaps the installed copies and the Master for r.SourceDir without
// changing which agents read the skill. Any failure restores what was there.
func (m Mutation) Resync(r Resync) (swapped []string, hash string, err error) {
	guard, err := m.lockFor("resync skill")
	if err != nil {
		return nil, "", lockBusy(err)
	}
	defer guard.Release()
	targets, declared, hash, err := m.checkResync(r.Name, r.SourceDir, r.Scan(), r.Unchanged)
	if err != nil {
		return nil, "", err
	}
	if m, err = m.forContent(r.Name, r.SourceDir); err != nil {
		return nil, "", err
	}
	if !m.OverwriteEdits {
		switch edited, proven := Edited(r.Name, m.Scope, targets, r.SourceDir, r.Recorded); {
		case r.Ask && !proven:
			return nil, "", ErrEditUnproven
		case edited:
			return nil, "", locallyEdited(r.Name, m.Scope, targets, r.SourceDir)
		}
	}
	// The Master, when there is one: refuseConflictingCopy found the others equal.
	if err := m.inspect(r.Name, targets[len(targets)-1], r.SourceDir); err != nil {
		return nil, "", err
	}

	// Every target is staged before the first rename, and every old directory is
	// kept until the lock write commits.
	swaps, err := m.prepareSwaps(r.SourceDir, targets)
	if err != nil {
		return nil, "", swapFailed(model.IOMessage(err))
	}
	undo := func(cause string) string {
		if failed := m.rollbackSwaps(swaps); failed != "" {
			return cause + "; rollback also failed: " + failed
		}
		return cause
	}
	if declared != r.Name {
		for _, s := range swaps {
			if err := setName(paths.Join(s.staged, "SKILL.md"), r.Name); err != nil {
				return nil, "", swapFailed(undo(s.target + ": " + model.IOMessage(err)))
			}
		}
	}
	installed := installedHash(swaps[0].staged)
	for _, s := range swaps {
		if err := s.commit(); err != nil {
			return nil, "", swapFailed(undo(s.target + ": " + model.IOMessage(err)))
		}
	}
	if err := updateLockHash(r.Name, m.Scope, hash, installed, r.RefCommit); err != nil {
		return nil, "", resyncError("SKILL_LOCK_ERROR", undo(err.Error()))
	}
	for _, s := range swaps {
		old, _ := retire(s.backupRoot)
		m.cleanup(old)
		m.cleanup(s.stageRoot)
	}
	return targets, hash, nil
}

// PreflightUpdate is the refusal Resync would give the content of fetched, without
// the lock and without writing. That of an edited skill is left to the caller.
func (m Mutation) PreflightUpdate(name, fetched string, edited bool, holders []Holder) error {
	targets, _, _, err := m.checkResync(name, fetched, holders, func() error { return nil })
	if err != nil || edited && !m.OverwriteEdits {
		return err
	}
	return m.inspect(name, targets[len(targets)-1], fetched)
}

// setName gives a staged SKILL.md the local name, leaving its body as it is.
func setName(path, name string) error {
	text, err := paths.ReadFile(path)
	if err != nil {
		return err
	}
	if text, err = renamedMarker(text, name); err != nil {
		return err
	}
	return os.WriteFile(path, text, 0o666)
}

func renamedMarker(text []byte, name string) ([]byte, error) {
	front, _, err := skill.ParseFrontmatter(string(text))
	if err != nil {
		return nil, err
	}
	front.Values["name"] = serdeyaml.String(name)
	yaml, err := marshalSorted(front.Values)
	if err != nil {
		return nil, err
	}
	return []byte("---\n" + yaml + "---" + strings.SplitN(string(text), "---", 3)[2]), nil
}

func swapFailed(detail string) error {
	return resyncError("SKILL_SYNC_ERROR", "failed to replace installed skill: "+detail)
}

// dirSwap replaces one directory, keeping the old one until told otherwise.
type dirSwap struct {
	target, stageRoot, staged, backupRoot, backup string
	had, moved, committed                         bool
}

func (m Mutation) prepareSwap(source, target string) (*dirSwap, error) {
	parent := paths.Parent(target)
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return nil, err
	}
	stageRoot, err := uniqueTempDir(parent, ".aghub-stage")
	if err != nil {
		return nil, err
	}
	s := &dirSwap{target: target, stageRoot: stageRoot, staged: paths.Join(stageRoot, "skill")}
	err = copyTree(source, s.staged)
	if err == nil {
		err = RegularMarker(paths.Join(s.staged, "SKILL.md"))
	}
	if err == nil {
		s.backupRoot, err = uniqueTempDir(parent, ".aghub-backup")
	}
	if err != nil {
		m.cleanup(stageRoot)
		return nil, err
	}
	// Named for the target, so that sweep knows what a killed run left there.
	s.backup = paths.Join(s.backupRoot, paths.FileName(target))
	_, err = os.Lstat(target)
	s.had = err == nil
	return s, nil
}

func (m Mutation) prepareSwaps(source string, targets []string) ([]*dirSwap, error) {
	var out []*dirSwap
	for _, target := range targets {
		s, err := m.prepareSwap(source, target)
		if err != nil {
			m.rollbackSwaps(out)
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (s *dirSwap) commit() error {
	if s.had {
		if err := os.Rename(s.target, s.backup); err != nil {
			return err
		}
		s.moved = true
	}
	if err := os.Rename(s.staged, s.target); err != nil {
		return err
	}
	s.committed = true
	return nil
}

// rollbackSwaps restores every replaced target, newest first. It never deletes a
// backup it could not move back, and says where that is.
func (m Mutation) rollbackSwaps(swaps []*dirSwap) string {
	var failures []string
	for _, s := range slices.Backward(swaps) {
		var err error
		if s.moved || s.committed {
			// Aside in one step: a target removed halfway would hide from sweep
			// that the backup is the only whole copy.
			if s.committed {
				err = os.Rename(s.target, s.staged)
			}
			if err == nil && s.had {
				err = os.Rename(s.backup, s.target)
			}
		}
		_, kept := os.Lstat(s.backup)
		if err != nil {
			failure := s.target + ": " + model.IOMessage(err)
			if kept == nil {
				failure += "; original retained at " + paths.Native(s.backup)
			}
			failures = append(failures, failure)
		}
		m.cleanup(s.stageRoot)
		if err == nil || kept != nil {
			m.cleanup(s.backupRoot)
		}
	}
	return strings.Join(failures, "; ")
}

func (m Mutation) cleanup(dir string) {
	if err := paths.RemoveDirAll(dir); err != nil {
		m.Log.Warnf("failed to remove skill-swap temp %s: %s", paths.Native(dir), model.IOMessage(err))
	}
}

var tempCounter atomic.Uint64

// uniqueTempDir names a swap temp as the Rust build does and keeps the default
// directory mode, so one left behind reads the same from either build.
func uniqueTempDir(parent, prefix string) (string, error) {
	for range 100 {
		dir := paths.Join(parent, fmt.Sprintf("%s-%d-%d", prefix, os.Getpid(), tempCounter.Add(1)-1))
		if err := os.Mkdir(dir, 0o777); !errors.Is(err, fs.ErrExist) {
			return dir, err
		}
	}
	return "", errors.New("could not create unique staging directory")
}
