package skills

import (
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// losesText reports whether an existing Master would be kept in place of the
// text of wanted, where Rust answers success and drops the new text. The same
// text is let through: one add per agent is how a client grants a new skill to
// several.
func losesText(master string, wanted model.Skill) bool {
	if _, ok := masterOnDisk(master, wanted.Name); !ok {
		return false // refused below, for not parsing
	}
	for _, name := range []string{"SKILL.md", "skill.md"} {
		if old, err := paths.ReadFile(paths.Join(master, name)); err == nil {
			return string(old) != formatSkill(wanted, nil, nil)
		}
	}
	return false
}

// Add creates a skill from its fields: the Master once, then agent's link to
// it. An existing Master is left as it is.
func (m Mutation) Add(agent model.AgentType, wanted model.Skill) (Installed, error) {
	var none Installed
	store := MasterStoreDir(m.Scope)
	if store == "" {
		return none, model.InvalidConfig("Cannot resolve the .aghub Master store directory")
	}
	// Spans the duplicate check, the Master write and the link.
	held, err := m.guard("add skill")
	if err != nil {
		return none, err
	}
	defer held.Release()
	current, err := m.Load(agent)
	if err != nil {
		return none, err
	}

	safe := sanitize.Name(wanted.Name)
	master := paths.Join(store, safe)
	if losesText(master, wanted) {
		return none, &model.Error{Code: model.CodeResourceExists, Message: "A skill named '" + wanted.Name +
			"' already exists with different content, so nothing was changed. Edit that skill, or choose another name."}
	}
	if i := slices.IndexFunc(current, func(s model.Skill) bool { return s.Name == wanted.Name }); i >= 0 {
		if dir := referrerDir(agent, m.Scope); dir != "" {
			slot := paths.Join(dir, safe)
			real, err := paths.Canonicalize(master)
			if err != nil {
				real = master
			}
			if target, err := paths.Canonicalize(slot); isLink(slot) && err == nil && paths.Same(target, real) {
				return Installed{Skill: current[i], AlreadyInstalled: true, listed: true}, nil
			}
		}
		return none, model.ResourceExists("skill", wanted.Name)
	}
	m.Log.Debugf("adding skill '%s' (universal layout) for agent '%s'", wanted.Name, agent)

	if err := ensureStoreParent(master); err != nil {
		return none, ioFailure(err)
	}
	existed := paths.Exists(master)
	if existed {
		m.Log.Warnf("canonical '%s' already exists; reusing without overwriting SKILL.md (use `aghub update` to refresh content)", paths.Native(master))
	} else {
		if err := stageMaster(master, func(stage string) error {
			return os.WriteFile(paths.Join(stage, "SKILL.md"), []byte(formatSkill(wanted, nil, nil)), 0o666)
		}); err != nil {
			return none, ioFailure(err)
		}
	}
	done, err := m.Materialize(master, safe, []model.AgentType{agent})
	if err != nil {
		return none, err
	}
	// A Master written above stays behind when the link fails, as in Rust.
	if err := singleAgentInstalled(done.Results, wanted.Name); err != nil {
		return none, err
	}

	onDisk := wanted
	if existed {
		found, ok := masterOnDisk(master, wanted.Name)
		if !ok {
			Rollback(wanted.Name, m.Scope, done.CreatedDirs, false)
			return none, model.InvalidConfig("the existing master at '" + paths.Native(master) + "' does not parse, so nothing " +
				"can read it and aghub cannot report what is installed. Fix or remove that master, then re-run.")
		}
		onDisk = found
	} else {
		md := strings.ToValidUTF8(paths.Join(master, "SKILL.md"), "\uFFFD")
		onDisk.Enabled, onDisk.SourcePath, onDisk.CanonicalPath = true, &md, &md
	}
	return Installed{Skill: onDisk, Materialized: done}, nil
}
