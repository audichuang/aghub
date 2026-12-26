package skills

import (
	"os"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// AgentResult is what one target of an install got.
type AgentResult struct {
	Agent model.AgentType
	// Installed: the agent can read the skill now, through a fresh link or one
	// that was already right.
	Installed bool
	Error     string
	conflict  bool // something else holds the slot
}

// Materialized is what an install did, the receipt a rollback works from.
type Materialized struct {
	Results []AgentResult
	// CreatedMaster: this call claimed and wrote the Master.
	CreatedMaster bool
	// CreatedDirs are the Referrer directories that got a fresh link.
	CreatedDirs []string
}

// Materialize copies source into the Master <store>/name, unless it is there,
// and links it for every target. A target that cannot hold skills in the scope
// refuses the whole request before any write.
func (m Mutation) Materialize(source, name string, targets []model.AgentType) (Materialized, error) {
	return m.materialize(copyOf(source), name, targets)
}

// materialize is Materialize for a Master that fill makes.
func (m Mutation) materialize(fill func(stage string) error, name string, targets []model.AgentType) (Materialized, error) {
	var done Materialized
	scope := m.Scope
	store := MasterStoreDir(scope)
	if store == "" {
		for _, agent := range targets {
			done.Results = append(done.Results, AgentResult{Agent: agent, Error: "Cannot resolve the .aghub Master store directory"})
		}
		return done, nil
	}
	if len(targets) == 0 {
		return done, nil
	}
	var refused, dirs []string
	for _, agent := range targets {
		m.Probe(agent)
		switch dir := referrerDir(agent, scope); {
		case dir == "":
			refused = append(refused, "agent '"+string(agent)+"' does not support persistent skill creation in this scope")
		case !slices.ContainsFunc(dirs, func(d string) bool { return paths.Same(d, dir) }):
			// Agents sharing a slot must not see the link this call made as old.
			dirs = append(dirs, dir)
		}
	}
	if len(refused) > 0 {
		return done, model.InvalidConfig("skill install preflight failed: " + strings.Join(refused, "; ") + "; nothing was written")
	}
	report, err := installUniversal(fill, paths.Join(store, name), dirs, scope.ProjectRoot != "")
	done.CreatedMaster, done.CreatedDirs = report.createdMaster, report.linked
	has := func(list []string, dir string) bool {
		return slices.ContainsFunc(list, func(d string) bool { return paths.Same(d, dir) })
	}
	for _, agent := range targets {
		dir := referrerDir(agent, scope)
		row := AgentResult{Agent: agent}
		switch failure := report.failed[dir]; {
		case err != nil:
			row.Error = err.Error()
		case failure != nil:
			row.Error = failure.Error()
		case has(report.conflicts, dir):
			row.conflict = true
			row.Error = "A real directory or a foreign link already occupies this skill slot; it was not overwritten"
		default:
			row.Installed = has(report.linked, dir) || has(report.present, dir)
		}
		done.Results = append(done.Results, row)
	}
	return done, nil
}

// singleAgentInstalled is the error contract of a single-agent add. Rust says
// "already exists" of every failure, a full disk included.
func singleAgentInstalled(results []AgentResult, skill string) error {
	switch {
	case len(results) > 0 && results[0].Error == "":
		return nil
	case len(results) > 0 && strings.Contains(results[0].Error, errLinkedStore.Error()):
		return model.InvalidConfig(errLinkedStore.Error())
	}
	if len(results) == 0 || results[0].conflict {
		return model.ResourceExists("skill", skill)
	}
	return &model.Error{Code: model.CodeIO, Message: "IO error: " + results[0].Error}
}

// Rollback undoes a Materialize from its own receipt: clears the links it made
// in dirs, then removes the Master only when removeMaster says this call wrote it.
func Rollback(name string, scope model.WriteScope, dirs []string, removeMaster bool) {
	safe := sanitize.Name(name)
	roots := allowedRoots(dirs, scope.ProjectRoot)
	for _, dir := range dirs {
		target := paths.Join(dir, safe)
		// Unlinked, never removed recursively: that would delete the Master.
		if isLink(target) {
			_ = Unlink(target)
		} else if info, err := os.Lstat(target); err == nil {
			if info.IsDir() && contained(target, roots) {
				_ = paths.RemoveDirAll(target)
			} else if info.Mode().IsRegular() {
				_ = os.Remove(target)
			}
		}
	}
	store := MasterStoreDir(scope)
	if !removeMaster || store == "" {
		return
	}
	if master := paths.Join(store, safe); paths.Exists(master) && contained(master, roots) {
		_ = paths.RemoveDirAll(master)
	}
}

// linkedTo reports whether agent's slot for name is a link reaching master.
func linkedTo(agent model.AgentType, scope model.WriteScope, name, master string) bool {
	dir := referrerDir(agent, scope)
	if dir == "" {
		return false
	}
	slot := paths.Join(dir, name)
	real, err := paths.Canonicalize(master)
	if err != nil || !isLink(slot) {
		return false
	}
	target, err := paths.Canonicalize(slot)
	return err == nil && paths.Same(target, real)
}
