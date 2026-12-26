// Package manage applies MCP server and sub-agent writes to one agent's
// configuration, and moves those resources between agents.
package manage

import (
	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// Manager writes one agent's config in one scope. Root is "" for the global one.
type Manager struct {
	D    *agents.Descriptor
	Root string
	Log  output.Log
	// Res is what was last read; every write reads again under its lock.
	Res load.Resources
}

// New is an unloaded manager.
func New(id model.AgentType, root string, log output.Log) *Manager {
	return &Manager{D: agents.Get(id), Root: root, Log: log}
}

// Scope is the one scope the manager writes.
func (m *Manager) Scope() model.ResourceScope {
	if m.Root == "" {
		return model.GlobalOnly
	}
	return model.ProjectOnly
}

// Load reads the agent's resources.
func (m *Manager) Load() (err error) {
	m.Res, err = load.Load(m.D, m.Root, m.Scope(), m.Log)
	return err
}

func (m *Manager) agent() string { return string(m.D.ID) }
