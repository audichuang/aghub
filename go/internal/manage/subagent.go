package manage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/subagent"
)

// SubAgent is the loaded definition of that name, nil when absent.
func (m *Manager) SubAgent(name string) *model.SubAgent {
	if i := indexSubAgent(m.Res.SubAgents, name); i >= 0 {
		return &m.Res.SubAgents[i]
	}
	return nil
}

func indexSubAgent(list []model.SubAgent, name string) int {
	return slices.IndexFunc(list, func(a model.SubAgent) bool { return a.Name == name })
}

// SupportsSubAgents reports whether the agent has sub-agents in the scope.
func (m *Manager) SupportsSubAgents() bool {
	return m.D.SubAgents != nil && m.D.SubAgentDir(m.Root, m.Scope()) != ""
}

func (m *Manager) reloadSubAgents() (err error) {
	if !m.SupportsSubAgents() {
		return m.unsupported("mutate", "sub-agent")
	}
	m.Res.SubAgents, err = subagent.Load(m.D, m.Root, m.Scope())
	return err
}

// lockSubAgents reads under the lock: the earlier load may predate another
// process's write.
func (m *Manager) lockSubAgents() (*lock.Guard, error) {
	if !m.SupportsSubAgents() {
		return nil, m.unsupported("mutate", "sub-agent")
	}
	guard, err := lock.AcquireConfig("sub-agent write", m.Root)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok { // also on a panic, which a server survives
			guard.Release()
		}
	}()
	if err := m.reloadSubAgents(); err != nil {
		return nil, err
	}
	ok = true
	return guard, nil
}

func (m *Manager) save(list ...model.SubAgent) error {
	return subagent.Save(m.D, m.Root, m.Scope(), list)
}

// AddSubAgent writes a new definition, and only that one.
func (m *Manager) AddSubAgent(a model.SubAgent) error {
	guard, err := m.lockSubAgents()
	if err != nil {
		return err
	}
	defer guard.Release()
	if m.SubAgent(a.Name) != nil {
		return model.ResourceExists("sub_agent", a.Name)
	}
	m.Log.Debugf("added sub-agent, saving for agent '%s' in scope %s", m.agent(), scopeDebug(m.Scope()))
	if err := m.save(a); err != nil {
		return err
	}
	m.Res.SubAgents = append(m.Res.SubAgents, a)
	return nil
}

// UpdateSubAgent overwrites the fields given.
func (m *Manager) UpdateSubAgent(name string, description, instruction *string) error {
	_, err := m.PatchSubAgent(name, name, description, instruction)
	return err
}

// PatchSubAgent is UpdateSubAgent that can also rename: the definition moves to
// the file of newName. The result still names the file it was read from.
func (m *Manager) PatchSubAgent(name, newName string, description, instruction *string) (model.SubAgent, error) {
	var none model.SubAgent
	guard, err := m.lockSubAgents()
	if err != nil {
		return none, err
	}
	defer guard.Release()
	renamed := newName != name
	if renamed && indexSubAgent(m.Res.SubAgents, newName) >= 0 {
		return none, model.ResourceExists("sub_agent", newName)
	}
	i := indexSubAgent(m.Res.SubAgents, name)
	if i < 0 {
		return none, model.ResourceNotFound("sub_agent", name)
	}
	a := m.Res.SubAgents[i]
	a.Name = newName
	if description != nil {
		a.Description = description
	}
	if instruction != nil {
		a.Instruction = instruction
	}
	m.Log.Debugf("updated sub-agent '%s', saving for agent '%s' in scope %s", name, m.agent(), scopeDebug(m.Scope()))
	if err := m.save(a); err != nil {
		return none, err
	}
	m.Res.SubAgents[i] = a
	// Saving leaves other files alone, so the old one would come back as a
	// second definition. It goes only once the new one reads back.
	if renamed && a.SourcePath != nil {
		current, err := subagent.Load(m.D, m.Root, m.Scope())
		if err != nil {
			return none, err
		}
		j := indexSubAgent(current, newName)
		if j < 0 || current[j].SourcePath == nil {
			return none, model.InvalidConfig("Renamed sub-agent '" + newName + "' could not be read back")
		}
		if !samePath(a.SourcePath, current[j].SourcePath) {
			if err := os.Remove(*a.SourcePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				m.Log.Warnf("failed to delete stale sub-agent file '%s': %s", paths.Native(*a.SourcePath), model.IOMessage(err))
				return none, model.IOError(err)
			}
		}
	}
	return a, nil
}

// unchanged is what a reconcile requires of the source it is about to delete.
type unchanged struct {
	expected model.SubAgent
	copying  bool
}

// RemoveSubAgent previews or removes a definition.
func (m *Manager) RemoveSubAgent(name string, dryRun bool) (Removal, error) {
	return m.removeSubAgent(name, dryRun, nil, nil)
}

func (m *Manager) removeSubAgent(name string, dryRun bool, want *unchanged, check func() error) (Removal, error) {
	var none Removal
	if dryRun {
		if err := m.reloadSubAgents(); err != nil {
			return none, err
		}
	} else {
		guard, err := m.lockSubAgents()
		if err != nil {
			return none, err
		}
		defer guard.Release()
	}
	i := indexSubAgent(m.Res.SubAgents, name)
	if i < 0 {
		return none, model.ResourceNotFound("sub_agent", name)
	}
	current := m.Res.SubAgents[i]
	var out Removal
	if current.SourcePath != nil {
		out.Paths = []string{*current.SourcePath}
	}
	if want != nil {
		if !sameSource(current, want.expected) {
			return none, model.InvalidConfig("Sub-agent '" + name + "' changed during reconcile; the original was not removed")
		}
		if want.copying && m.D.ID == model.Codex {
			if current.SourcePath == nil {
				return none, model.InvalidConfig("Codex sub-agent source path unavailable")
			}
			extra, err := subagent.HasUnmanagedFields(*current.SourcePath)
			if err != nil {
				return none, err
			}
			if extra {
				return none, model.InvalidConfig("Sub-agent '" + name + "' gained unmanaged fields during reconcile; the original was not removed")
			}
		}
	}
	if dryRun {
		return out, nil
	}
	if check != nil {
		if err := check(); err != nil {
			return none, err
		}
	}

	// Park the file, save, then drop it: a failed save puts it back, so a
	// reported failure has changed nothing.
	tombs, err := m.entomb(out.Paths)
	if err != nil {
		return none, err
	}
	// Every definition of the name: saving a same-named sibling would write it
	// over the file just parked.
	rest := slices.DeleteFunc(slices.Clone(m.Res.SubAgents), func(a model.SubAgent) bool { return a.Name == name })
	m.Log.Debugf("removed sub-agent '%s', saving for agent '%s' in scope %s", name, m.agent(), scopeDebug(m.Scope()))
	if err := m.save(rest...); err != nil {
		m.restore(tombs)
		return none, err
	}
	m.Log.Debugf("saved %d sub-agents for agent '%s' in scope %s", len(rest), m.agent(), scopeDebug(m.Scope()))
	m.Res.SubAgents = rest
	for _, t := range tombs {
		if err := os.Remove(t.tomb); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.Log.Warnf("failed to clean up tombstone '%s': %s", paths.Native(t.tomb), model.IOMessage(err))
			return none, model.IOError(err)
		}
	}
	out.Executed = true
	return out, nil
}

type parked struct{ original, tomb string }

func tombPath(path string) string {
	ext := filepath.Ext(path)
	if ext == filepath.Base(path) { // a dot file has no extension
		ext = ""
	}
	return path[:len(path)-len(ext)] + ".md.aghub-tomb"
}

func (m *Manager) entomb(files []string) ([]parked, error) {
	var out []parked
	for _, path := range files {
		tomb := tombPath(path)
		switch _, err := os.Lstat(tomb); {
		case err == nil:
			return nil, model.InvalidConfig("Sub-agent recovery tombstone already exists: " + paths.Native(tomb))
		case !errors.Is(err, fs.ErrNotExist):
			return nil, model.IOError(err)
		}
		switch err := os.Rename(path, tomb); {
		case err == nil:
			out = append(out, parked{path, tomb})
		case !errors.Is(err, fs.ErrNotExist):
			m.Log.Warnf("failed removal of '%s': %s", paths.Native(path), model.IOMessage(err))
			m.restore(out)
			return nil, model.IOError(err)
		}
	}
	return out, nil
}

func (m *Manager) restore(tombs []parked) {
	for _, t := range tombs {
		if err := os.Rename(t.tomb, t.original); err != nil {
			m.Log.Warnf("failed to restore tombstone '%s' -> '%s': %s", paths.Native(t.tomb), paths.Native(t.original), model.IOMessage(err))
		}
	}
}

// sameContent ignores where a definition lives, which differs per agent.
func sameContent(a, b model.SubAgent) bool {
	return equalText(a.Description, b.Description) && equalText(a.Instruction, b.Instruction) &&
		equalYAML(a.ExtraFrontmatter, b.ExtraFrontmatter)
}

func sameSource(current, expected model.SubAgent) bool {
	return current.Name == expected.Name && sameContent(current, expected) &&
		samePath(current.SourcePath, expected.SourcePath)
}

func samePath(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return paths.ResolveExisting(*a) == paths.ResolveExisting(*b)
}

func equalText(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// equalYAML is serde_yaml's equality: mappings compare without order, and an
// absent mapping equals an empty one.
func equalYAML(a, b *serdeyaml.Node) bool {
	if a == nil || b == nil {
		return (a == nil || len(a.Content) == 0) && (b == nil || len(b.Content) == 0)
	}
	if a.Kind != b.Kind || a.Custom != b.Custom || len(a.Content) != len(b.Content) {
		return false
	}
	switch a.Kind {
	case serdeyaml.Scalar:
		return a.Tag == b.Tag && a.Value == b.Value
	case serdeyaml.Sequence:
		return slices.EqualFunc(a.Content, b.Content, equalYAML)
	}
next:
	for i := 0; i+1 < len(a.Content); i += 2 {
		for j := 0; j+1 < len(b.Content); j += 2 {
			if equalYAML(a.Content[i], b.Content[j]) && equalYAML(a.Content[i+1], b.Content[j+1]) {
				continue next
			}
		}
		return false
	}
	return true
}
