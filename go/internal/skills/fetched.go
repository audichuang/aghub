package skills

import (
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// Fetched is one skill of a fetched source to install and track.
type Fetched struct {
	// SkillFile is the fetched SKILL.md.
	SkillFile string
	Source    skill.LockSource
	// ProjectSource is Source as a project lock records it.
	ProjectSource skill.LockSource
	// SkillPath is the lock's repo-relative path.
	SkillPath string
	RefCommit *string
	// ExpectedName, when set, refuses content under another name.
	ExpectedName *string
}

// FetchedReport is what an install changed, which is what a caller may undo.
type FetchedReport struct {
	Name                   string
	WroteLock, CreatedLock bool
	ReplacedGlobal         *lock.GlobalEntry
	ReplacedLocal          *lock.LocalEntry
	Hash                   string
	Materialized
}

// RenamedMessage tells the lock owner how to follow an upstream rename.
func RenamedMessage(old, renamed string) string {
	return "Skill '" + old + "' was renamed to '" + renamed + "' in the source. Delete the old skill and install '" +
		renamed + "' instead."
}

// name checks the fetched skill itself, before anything is locked or written.
func (f Fetched) name() (string, error) {
	if err := RegularMarker(f.SkillFile); err != nil {
		return "", model.ValidationFailed(err.Error())
	}
	parsed, err := skill.Parse(f.SkillFile)
	if err != nil {
		return "", model.InvalidConfig("Failed to parse skill: " + err.Error())
	}
	if f.ExpectedName != nil && parsed.Name != *f.ExpectedName {
		return "", model.ValidationFailed(RenamedMessage(*f.ExpectedName, parsed.Name))
	}
	return parsed.Name, nil
}

func (f Fetched) guard(name string, scope model.WriteScope) error {
	_, err := Adoption{Name: name, SourceRoot: skillSourceRoot(f.SkillFile), Scope: scope, Source: f.Source,
		Fetched: f.Source.SourceType != "local"}.Guard()
	return err
}

// PreflightFetched is the refusal InstallFetched would give, without the lock
// and without writing.
func PreflightFetched(f Fetched, scope model.WriteScope) error {
	name, err := f.name()
	if err != nil {
		return err
	}
	return f.guard(name, scope)
}

// recorded is the entry an install would replace.
type recorded struct{ ref, path, commit *string }

func recordedEntry(name string, scope model.WriteScope) (recorded, bool) {
	if scope.ProjectRoot == "" {
		e, ok := lock.ReadGlobal().Skills[name]
		return recorded{e.Ref, e.SkillPath, e.RefCommit}, ok
	}
	e, ok := lock.ReadLocal(scope.ProjectRoot).Skills[name]
	return recorded{e.Ref, e.SkillPath, e.RefCommit}, ok
}

func same(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// InstallFetched copies an already fetched skill into the Master, links it for
// targets and records its source. A failure after a write undoes what this call
// created and nothing else.
func (m Mutation) InstallFetched(f Fetched, targets []model.AgentType) (FetchedReport, error) {
	var none FetchedReport
	name, err := f.name()
	if err != nil {
		return none, err
	}
	// Held from the first read of the guard through the lock write.
	held, err := m.guard("install skill")
	if err != nil {
		return none, err
	}
	defer held.Release()
	root := skillSourceRoot(f.SkillFile)
	hash, err := skill.FolderHash(root)
	if err != nil {
		return none, model.InvalidConfig("Failed to hash skill: " + err.Error())
	}
	if err := f.guard(name, m.Scope); err != nil {
		return none, err
	}
	owner, tracked := recordedEntry(name, m.Scope)
	// Before the first write: an unreadable lock must not leave an untracked skill.
	if err := lock.EnsureWritable(m.Scope.ProjectRoot == "", m.Scope.ProjectRoot); err != nil {
		return none, ioFailure(err)
	}
	safe := sanitize.Name(name)
	done, err := m.Materialize(root, safe, targets)
	if err != nil {
		return none, err
	}
	report := FetchedReport{Name: name, Hash: hash, Materialized: done}
	covered := false
	for _, r := range done.Results {
		covered = covered || r.Error == ""
	}
	// The lock follows what was created, or a changed coordinate: a re-run that
	// changed nothing must not rewrite it.
	differs := func(want, have *string) bool { return want != nil && !same(want, have) }
	heal := tracked && (differs(f.Source.Ref, owner.ref) || differs(f.RefCommit, owner.commit) ||
		owner.path == nil || *owner.path != f.SkillPath)
	if !done.CreatedMaster && len(done.CreatedDirs) == 0 && !(!tracked && covered) && !heal {
		return report, nil
	}
	undo := func(err error) (FetchedReport, error) {
		Rollback(name, m.Scope, done.CreatedDirs, done.CreatedMaster)
		return none, err
	}
	if err := verifyMaster(name, m.Scope, root); err != nil {
		return undo(err)
	}
	// An omitted coordinate is kept, and a recorded commit certifies one (ref,
	// skillPath) pair only.
	source, commit := f.Source, f.RefCommit
	if m.Scope.ProjectRoot != "" {
		source = f.ProjectSource
	}
	if tracked {
		if source.Ref == nil {
			source.Ref = owner.ref
		}
		if commit == nil && owner.path != nil && *owner.path == f.SkillPath && same(owner.ref, source.Ref) {
			commit = owner.commit
		}
	}
	path := f.SkillPath
	if m.Scope.ProjectRoot == "" {
		report.ReplacedGlobal, err = skill.WriteGlobalInstallLock(name, source, &path, root, commit)
	} else {
		report.ReplacedLocal, err = skill.WriteProjectInstallLock(name, source, &path, root, m.Scope.ProjectRoot, commit)
	}
	if err != nil {
		return undo(ioFailure(err))
	}
	report.WroteLock = true
	report.CreatedLock = report.ReplacedGlobal == nil && report.ReplacedLocal == nil
	return report, nil
}

// verifyMaster checks that the Master about to be recorded holds the fetched
// content, as far as the copier carries it.
func verifyMaster(name string, scope model.WriteScope, source string) error {
	store := MasterStoreDir(scope)
	if store == "" {
		return model.ValidationFailed("Master for skill '" + name + "' could not be resolved before the source lock write; the lock was not written")
	}
	master := paths.Join(store, sanitize.Name(name))
	if err := ensureLinkFree(name, master); err != nil {
		return err
	}
	if err := RegularMarker(paths.Join(master, "SKILL.md")); err != nil {
		return model.ValidationFailed(err.Error())
	}
	var hashes [2]string
	for i, dir := range []string{master, source} {
		var err error
		if hashes[i], err = skill.ComparisonHash(dir); err != nil {
			return model.ValidationFailed("Master for skill '" + name + "' could not be verified: " + err.Error())
		}
	}
	if hashes[0] != hashes[1] {
		return model.ValidationFailed("Master for skill '" + name + "' does not match the fetched content before the source lock write; the lock was not written")
	}
	return nil
}
