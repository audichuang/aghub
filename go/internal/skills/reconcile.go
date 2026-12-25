package skills

// What a reconcile asks of the removal engine.

import (
	"slices"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Lock takes the mutation lock of the scope until release.
func (m Mutation) Lock(op string) (release func(), err error) {
	held, err := m.guard(op)
	if err != nil {
		return nil, err
	}
	return held.Release, nil
}

// HoldersOf are the agents that discover name, an unreadable one included.
func (r Remover) HoldersOf(name string) []model.AgentType {
	holders, _ := r.holders(name, nil)
	return holders
}

// Managed reports whether the user has agent turned on.
func (r Remover) Managed(agent model.AgentType) bool { return !slices.Contains(r.disabled(), agent) }

// ReadsAny reports whether one of dirs lies inside what agent reads: an entry
// there serves the skill to it.
func (r Remover) ReadsAny(agent model.AgentType, dirs []string) bool {
	return slices.ContainsFunc(readPaths(agent, r.root(), r.resources()), func(read string) bool {
		read = paths.ResolveExisting(read)
		return slices.ContainsFunc(dirs, func(dir string) bool { return paths.Within(paths.ResolveExisting(dir), read) })
	})
}

func (resp RemovalResponse) row(agent model.AgentType) *RemovalRow {
	for i := range resp.Rows {
		if resp.Rows[i].Agent == agent {
			return &resp.Rows[i]
		}
	}
	return nil
}

// Outcome is what happened to agent's row, "" without one.
func (resp RemovalResponse) Outcome(agent model.AgentType) string {
	if row := resp.row(agent); row != nil {
		return row.outcome
	}
	return ""
}

// SharedRefusal words the refusal of a delete that would leave the skill served.
type SharedRefusal func(agent model.AgentType, stillReadFrom []string) error

// DeleteResult is what agent's row means to a reconcile.
func (resp RemovalResponse) DeleteResult(name string, agent model.AgentType, shared SharedRefusal) error {
	row := resp.row(agent)
	switch {
	case row == nil:
		return model.ResourceNotFound("skill", name)
	case row.Err != nil:
		return row.Err
	case row.verdict.kind == verdictAbsent:
		return model.ResourceNotFound("skill", name)
	case row.verdict.kind != verdictRefused:
		return nil
	case len(row.stillReadFrom) == 0:
		return model.Unsupported("Cannot remove for this agent alone " + row.verdict.reason + " for " + string(agent) + " agent")
	}
	return shared(row.Agent, row.stillReadFrom)
}

// PreflightDelete refuses, before anything is written, a delete the dry run dry
// shows would not take the skill away. restored: a copy of the same reconcile
// would serve it to the agent again.
func (resp RemovalResponse) PreflightDelete(name string, agent model.AgentType, restored bool, shared SharedRefusal) error {
	row := resp.row(agent)
	if restored || row != nil && row.verdict.masterKept() {
		var still []string
		if row != nil {
			still = row.stillReadFrom
		}
		return shared(agent, still)
	}
	if row != nil && row.loadError {
		return nil
	}
	if err := resp.DeleteResult(name, agent, shared); !notFound(err) {
		return err
	}
	return nil
}
