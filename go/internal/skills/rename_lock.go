package skills

import (
	"cmp"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// carryLock moves the lock entry of current to renamed, which Rust does not do:
// its entry stays under a name nothing is installed as, and updates stop. The
// entry moves only when the folder of the marker at path is the installation the
// lock is about, not a private copy that happens to share the name. It returns
// what puts the entry back, nil when it did not move. edited says that the user
// changed the skill, which its new content no longer tells.
func (m Mutation) carryLock(path, name, renamed string, edited bool) (undo func(), err error) {
	if _, locked := LockOwner(name, m.Scope); !locked {
		return nil, nil
	}
	old := sanitize.Name(name)
	parent := paths.Parent(path)
	if paths.FileName(parent) != old {
		return nil, nil
	}
	real, err := paths.Canonicalize(parent)
	if err != nil {
		return nil, nil
	}
	same := func(other string) bool {
		target, err := paths.Canonicalize(other)
		return err == nil && paths.Same(target, real)
	}
	master := ""
	if store := MasterStoreDir(m.Scope); store != "" {
		master = paths.Join(store, old)
	}
	if paths.Exists(master) {
		if !same(master) {
			return nil, nil
		}
	} else {
		for _, dir := range AgentSkillDirs(m.Scope) {
			if other := paths.Join(dir, old); paths.Exists(other) && !same(other) {
				return nil, nil
			}
		}
	}
	// An entry already under the new name is somebody's source; keep both.
	if _, taken := LockOwner(renamed, m.Scope); taken {
		m.Log.Warnf("the lock already has an entry '%s'; the entry '%s' stays", renamed, name)
		return nil, nil
	}
	hash, before := lockedHash(name, m.Scope)
	mark := ""
	if edited && hash != "" {
		mark = editedMark
	}
	extra := withInstalledHash(lock.WithUpstreamName(before, cmp.Or(lock.UpstreamName(before), name), renamed), hash, mark)
	if err := moveEntry(name, renamed, extra, m.Scope); err != nil {
		return nil, model.IOError(err)
	}
	return func() {
		if err := moveEntry(renamed, name, before, m.Scope); err != nil {
			m.Log.Warnf("could not put the lock entry '%s' back: %s", name, err)
		}
	}, nil
}

// moveEntry renames a lock entry and replaces its extra fields in one write.
func moveEntry(from, to string, extra map[string]any, scope model.WriteScope) error {
	if scope.ProjectRoot == "" {
		return lock.ModifyGlobal(func(f *lock.GlobalFile) {
			if e, ok := f.Skills[from]; ok {
				delete(f.Skills, from)
				e.Extra = extra
				f.Skills[to] = e
			}
		})
	}
	return lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		if e, ok := f.Skills[from]; ok {
			delete(f.Skills, from)
			e.Extra = extra
			f.Skills[to] = e
		}
	})
}

// UpstreamName is the source's name for the locked skill name, "" when it is
// the same.
func UpstreamName(name string, scope model.WriteScope) string {
	if scope.ProjectRoot == "" {
		return lock.UpstreamName(lock.ReadGlobal().Skills[name].Extra)
	}
	return lock.UpstreamName(lock.ReadLocal(scope.ProjectRoot).Skills[name].Extra)
}

// recordUpstreamName marks the entry of name as one renamed from upstream.
func recordUpstreamName(name, upstream string, scope model.WriteScope) error {
	if scope.ProjectRoot == "" {
		return lock.ModifyGlobal(func(f *lock.GlobalFile) {
			if e, ok := f.Skills[name]; ok {
				e.Extra = lock.WithUpstreamName(e.Extra, upstream, name)
				f.Skills[name] = e
			}
		})
	}
	return lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		if e, ok := f.Skills[name]; ok {
			e.Extra = lock.WithUpstreamName(e.Extra, upstream, name)
			f.Skills[name] = e
		}
	})
}
