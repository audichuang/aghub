package skills

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// CodeRenameTargetExists says the new name is taken.
const CodeRenameTargetExists = "RENAME_TARGET_EXISTS"

// RenameError is why a rename did not happen. An empty Code is a plain failure.
type RenameError struct{ Code, Message string }

func (e *RenameError) Error() string { return e.Message }

func renameError(message string) error { return &RenameError{Message: message} }

// DistinctNames refuses a rename whose two names share one directory: the
// install would write what the removal then deletes.
func DistinctNames(old, renamed string) error {
	if sanitize.Name(old) == sanitize.Name(renamed) {
		return &RenameError{Code: CodeRenameTargetExists, Message: "old_name and new_name resolve to the same on-disk skill directory; choose a distinct rename target"}
	}
	return nil
}

// TargetExists is the refusal of a taken new name.
func TargetExists(name string) error {
	return &RenameError{Code: CodeRenameTargetExists, Message: "A skill named '" + name +
		"' already exists in this scope (lock entry or on-disk directory); pick a rename target that does not already exist"}
}

// RenameDropsEdits is the refusal of a rename that would delete the user's edits.
func RenameDropsEdits(old string) error {
	return &RenameError{Code: CodeLocallyEdited, Message: "skill '" + old + "' was edited here since it was installed, and the rename " +
		"would drop those edits, so nothing was written; run the same command with --overwrite-edits to rename it and drop them"}
}

// NameExists reports a lock entry or an on-disk directory under name.
func NameExists(name string, scope model.WriteScope) bool {
	if _, ok := LockOwner(name, scope); ok {
		return true
	}
	safe := sanitize.Name(name)
	targets := AgentSkillDirs(scope)
	if store := MasterStoreDir(scope); store != "" {
		targets = append(targets, store)
	}
	for _, dir := range targets {
		if _, err := os.Lstat(paths.Join(dir, safe)); err == nil {
			return true
		}
	}
	return false
}

// Rename installs a skill under its new upstream name and removes the old one.
type Rename struct {
	Old, New string
	// Fetched is the new content; its SkillFile is "" when the folder is not in
	// the fetched tree.
	Fetched Fetched
	// Unchanged refuses, under the mutation lock, an old entry that moved since
	// the read that chose what was fetched.
	Unchanged func() error
	Scan      func() []Holder
	// As in Resync.
	Recorded string
	Ask      bool
}

// AcceptRename runs the whole rename under one lock. A failure at any step puts
// back the old name and takes away what this call made of the new one.
func (m Mutation) AcceptRename(r Rename) (hash string, installed []string, err error) {
	held, err := m.lockFor("accept rename")
	if err != nil {
		// A rename reports every lock failure as busy, resync only contention.
		return "", nil, &RenameError{Code: model.CodeMutationLockBusy, Message: lockBusy(err).Message}
	}
	defer held.Release()
	if err := DistinctNames(r.Old, r.New); err != nil {
		return "", nil, err
	}
	var targets []model.AgentType
	holders := r.Scan()
	for _, h := range holders {
		for _, s := range h.Skills {
			if s.Name == r.Old {
				targets = append(targets, h.Agent)
				break
			}
		}
	}
	if len(targets) == 0 {
		return "", nil, renameError("'" + r.Old + "' is locked but no installed copy was found")
	}
	if r.Fetched.SkillFile == "" {
		return "", nil, renameError("Locked skillPath was not found in fetched source")
	}
	parsed, err := skill.Parse(r.Fetched.SkillFile)
	if err != nil {
		return "", nil, renameError("Failed to parse fetched skill: " + err.Error())
	}
	if parsed.Name != r.New {
		return "", nil, renameError("Fetched SKILL.md declares name '" + parsed.Name + "', expected '" + r.New +
			"'. Verify the new_name matches the upstream source.")
	}
	dirs := AgentSkillDirs(m.Scope)
	if NameExists(r.New, m.Scope) {
		return "", nil, TargetExists(r.New)
	}

	// Snapshot before anything changes, so that a failure can put it back.
	snapshot, err := m.snapshot(r.Old, dirs)
	if err != nil {
		return "", nil, renameError(err.Error())
	}
	defer os.RemoveAll(snapshot.dir)
	oldEntry, locked := lockedEntry(r.Old, m.Scope)
	if !locked {
		label := "global"
		if m.Scope.ProjectRoot != "" {
			label = "project"
		}
		return "", nil, renameError("'" + r.Old + "' is not in the " + label + " lock; refusing to rename a skill that is not lock-managed")
	}
	if err := r.Unchanged(); err != nil {
		return "", nil, &RenameError{Code: CodeSourceChanged, Message: err.Error()}
	}

	if !m.OverwriteEdits {
		drops, err := m.RenameDrops(r.Old, holders)
		if err != nil {
			return "", nil, renameError(err.Error())
		}
		switch edited, proven := Edited(r.Old, m.Scope, drops, paths.Parent(r.Fetched.SkillFile), r.Recorded); {
		case r.Ask && !proven:
			return "", nil, ErrEditUnproven
		case edited:
			return "", nil, RenameDropsEdits(r.Old)
		}
	}

	// Undoes only what the install made of the new name. Without a report
	// nothing can be attributed, so every trace of the name goes: it was absent.
	undoNew := func(report *FetchedReport) {
		if report == nil {
			Rollback(r.New, m.Scope, dirs, true)
			_ = removeEntry(r.New, m.Scope)
			return
		}
		Rollback(r.New, m.Scope, report.CreatedDirs, report.CreatedMaster)
		switch {
		case report.CreatedLock:
			_ = removeEntry(r.New, m.Scope)
		case report.WroteLock:
			_ = putEntry(r.New, m.Scope, lockEntry{report.ReplacedGlobal, report.ReplacedLocal})
		}
	}

	wanted := r.Fetched
	wanted.ExpectedName = &r.New
	if old := installedRoots(holders, r.Old); len(old) > 0 {
		wanted.Replaces = old[0]
	}
	report, err := m.InstallFetched(wanted, targets)
	if err != nil {
		undoNew(nil)
		if findings := (*FindingsError)(nil); errors.As(err, &findings) {
			return "", nil, findings
		}
		return "", nil, renameError("Failed to install renamed skill: " + err.Error())
	}
	for _, row := range report.Results {
		if row.Error != "" {
			m.Log.Warnf("rename: install failed for agent '%s' installing '%s': %s", row.Agent, r.New, row.Error)
			undoNew(&report)
			return "", nil, renameError("Failed to install renamed skill: agent '" + string(row.Agent) + "' failed to install")
		}
	}
	if len(report.Results) == 0 {
		undoNew(&report)
		return "", nil, renameError("Failed to install renamed skill: no agent received the skill")
	}
	installed = []string{}
	for _, row := range report.Results {
		if !row.Installed {
			continue
		}
		if read := agents.Get(row.Agent).SkillReadPaths(m.Scope.ProjectRoot, resourceScope(m.Scope)); len(read) > 0 {
			installed = append(installed, paths.Join(read[0], r.New))
		}
	}

	// From here the old name is being removed, so a failure restores it too.
	undoAll := func(err error) (string, []string, error) {
		undoNew(&report)
		m.restore(snapshot)
		_ = putEntry(r.Old, m.Scope, oldEntry)
		return "", nil, renameError(err.Error())
	}
	if err := m.removeOld(r.Old, dirs); err != nil {
		return undoAll(err)
	}
	if err := removeEntry(r.Old, m.Scope); err != nil {
		return undoAll(errors.New("Failed to remove old lock entry '" + r.Old + "': " + err.Error()))
	}
	return report.Hash, installed, nil
}

type lockEntry struct {
	global *lock.GlobalEntry
	local  *lock.LocalEntry
}

func lockedEntry(name string, scope model.WriteScope) (lockEntry, bool) {
	if scope.ProjectRoot == "" {
		e, ok := lock.ReadGlobal().Skills[name]
		return lockEntry{global: &e}, ok
	}
	e, ok := lock.ReadLocal(scope.ProjectRoot).Skills[name]
	return lockEntry{local: &e}, ok
}

func removeEntry(name string, scope model.WriteScope) error {
	if scope.ProjectRoot == "" {
		if err := lock.ModifyGlobal(func(f *lock.GlobalFile) { delete(f.Skills, name) }); err != nil {
			return errors.New("global lock write failed: " + err.Error())
		}
		return nil
	}
	if err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) { delete(f.Skills, name) }); err != nil {
		return errors.New("project lock write failed: " + err.Error())
	}
	return nil
}

func putEntry(name string, scope model.WriteScope, entry lockEntry) error {
	switch {
	case scope.ProjectRoot == "" && entry.global != nil:
		return lock.ModifyGlobal(func(f *lock.GlobalFile) { f.Skills[name] = *entry.global })
	case scope.ProjectRoot != "" && entry.local != nil:
		return lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) { f.Skills[name] = *entry.local })
	}
	return nil
}

// snapshot is a copy of every location a rename removes, links kept as links.
type snapshot struct {
	dir   string
	saved [][2]string // live, backup
}

func (m Mutation) snapshot(name string, dirs []string) (snapshot, error) {
	safe := sanitize.Name(name)
	var targets []string
	for _, dir := range dirs {
		found, incomplete := removalEntries(dir, name, safe)
		if incomplete {
			return snapshot{}, errors.New("Cannot rename '" + name + "': a skills directory could not be listed completely, so aghub " +
				"cannot back up everything the rename would remove. Fix that directory, then re-run.")
		}
		targets = append(targets, found...)
	}
	if store := MasterStoreDir(m.Scope); store != "" {
		targets = append(targets, paths.Join(store, safe))
	}
	tmp, err := git.TempDir()
	if err != nil {
		return snapshot{}, errors.New("Failed to create snapshot backup dir: " + err.Error())
	}
	out := snapshot{dir: tmp}
	seen := map[string]bool{}
	for i, live := range targets {
		if seen[live] {
			continue
		}
		seen[live] = true
		info, err := os.Lstat(live)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			os.RemoveAll(tmp)
			return snapshot{}, errors.New("Failed to stat old skill target before rename: " + model.IOMessage(err))
		}
		backup := paths.Join(tmp, "snap-"+strconv.Itoa(i))
		if err := copyKeepingLinks(live, backup, info); err != nil {
			os.RemoveAll(tmp)
			return snapshot{}, errors.New("Failed to snapshot old skill before rename: " + model.IOMessage(err))
		}
		out.saved = append(out.saved, [2]string{live, backup})
	}
	return out, nil
}

// copyKeepingLinks copies from, recreating every link with its stored target.
func copyKeepingLinks(from, to string, info fs.FileInfo) error {
	if isLink(from) {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		absolute := target
		if !filepath.IsAbs(target) {
			absolute = paths.Join(paths.Parent(to), target)
		}
		return createLink(target, absolute, to)
	}
	if !info.IsDir() {
		return atomicfile.Copy(from, to)
	}
	if err := os.MkdirAll(to, 0o777); err != nil {
		return err
	}
	entries, err := paths.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		source := paths.Join(from, entry.Name())
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		if err := copyKeepingLinks(source, paths.Join(to, entry.Name()), info); err != nil {
			return err
		}
	}
	return nil
}

// restore puts every snapshotted location back, best effort. A link is only
// ever unlinked: recursing into one would delete the Master.
func (m Mutation) restore(s snapshot) {
	for _, pair := range s.saved {
		live, backup := pair[0], pair[1]
		if isLink(live) {
			_ = Unlink(live)
		} else if info, err := os.Lstat(live); err == nil {
			if info.IsDir() {
				_ = paths.RemoveDirAll(live)
			} else {
				_ = os.Remove(live)
			}
		}
		info, err := os.Lstat(backup)
		if err != nil {
			continue
		}
		_ = copyKeepingLinks(backup, live, info)
	}
}
