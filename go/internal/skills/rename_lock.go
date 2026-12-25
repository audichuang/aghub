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
// what puts the entry back.
func (m Mutation) carryLock(path, name, renamed string) (undo func(), err error) {
	undo = func() {}
	if _, locked := LockOwner(name, m.Scope); !locked {
		return undo, nil
	}
	old := sanitize.Name(name)
	parent, _ := splitLeaf(path)
	parent = trimSeparators(parent)
	if _, folder := splitLeaf(parent); folder != old {
		return undo, nil
	}
	real, err := canonical(parent)
	if err != nil {
		return undo, nil
	}
	same := func(other string) bool {
		target, err := canonical(other)
		return err == nil && samePath(target, real)
	}
	master := ""
	if store := MasterStoreDir(m.Scope); store != "" {
		master = paths.Join(store, old)
	}
	if paths.Exists(master) {
		if !same(master) {
			return undo, nil
		}
	} else {
		for _, dir := range AgentSkillDirs(m.Scope) {
			if other := paths.Join(dir, old); paths.Exists(other) && !same(other) {
				return undo, nil
			}
		}
	}
	// An entry already under the new name is somebody's source; keep both.
	if _, taken := LockOwner(renamed, m.Scope); taken {
		m.Log.Warnf("the lock already has an entry '%s'; the entry '%s' stays", renamed, name)
		return undo, nil
	}
	if err := moveEntry(name, renamed, m.Scope); err != nil {
		return undo, model.IOError(err)
	}
	return func() {
		if err := moveEntry(renamed, name, m.Scope); err != nil {
			m.Log.Warnf("could not put the lock entry '%s' back: %s", name, err)
		}
	}, nil
}

// moveEntry renames a lock entry in one write, keeping the source's name for it.
// Moving it back restores the entry.
func moveEntry(from, to string, scope model.WriteScope) error {
	carried := func(extra map[string]any) map[string]any {
		return lock.WithUpstreamName(extra, cmp.Or(lock.UpstreamName(extra), from), to)
	}
	if scope.ProjectRoot == "" {
		return lock.ModifyGlobal(func(f *lock.GlobalFile) {
			if e, ok := f.Skills[from]; ok {
				delete(f.Skills, from)
				e.Extra = carried(e.Extra)
				f.Skills[to] = e
			}
		})
	}
	return lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		if e, ok := f.Skills[from]; ok {
			delete(f.Skills, from)
			e.Extra = carried(e.Extra)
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
