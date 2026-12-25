package manage

import (
	"errors"
	"maps"
	"slices"

	"github.com/audichuang/aghub/go/internal/batch"
	"github.com/audichuang/aghub/go/internal/format"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func (m *Manager) unsupported(operation, resource string) error {
	return model.Unsupported("Cannot " + operation + " " + resource + " for " + m.agent() + " agent")
}

// MCP is the loaded server of that name, nil when absent.
func (m *Manager) MCP(name string) *model.McpServer {
	if i := indexMCP(m.Res.Mcps, name); i >= 0 {
		return &m.Res.Mcps[i]
	}
	return nil
}

func indexMCP(servers []model.McpServer, name string) int {
	return slices.IndexFunc(servers, func(s model.McpServer) bool { return s.Name == name })
}

func (m *Manager) supportsMCP() bool { return batch.SupportsMCP(m.D, model.Both) }

// MCPPath is the file the manager writes servers to, "" when the agent has
// none in this scope.
func (m *Manager) MCPPath() string { return m.D.MCPPath(m.Root, m.Scope()) }

func (m *Manager) readMCPs() ([]model.McpServer, error) {
	if !batch.SupportsMCP(m.D, m.Scope()) {
		return nil, model.Unsupported("Cannot read MCP server for " + m.agent() + " agent")
	}
	path := m.MCPPath()
	if path == "" || m.D.MCP == nil {
		return nil, nil
	}
	return format.Load(m.D.MCP, path)
}

func (m *Manager) saveMCPs(servers []model.McpServer) error {
	scope := scopeDebug(m.Scope())
	m.Log.Debugf("saving config for agent '%s' to scope %s", m.agent(), scope)
	if !m.supportsMCP() {
		if len(servers) == 0 {
			m.Log.Debugf("skipping config save for agent '%s' because there are no MCPs", m.agent())
			return nil
		}
		return m.unsupported("persist", "MCP servers")
	}
	if !batch.SupportsMCP(m.D, m.Scope()) || m.D.MCP == nil {
		return m.unsupported("persist", "MCP server")
	}
	path := m.MCPPath()
	if path == "" {
		return model.InvalidConfig("MCP path unavailable for " + scope + " scope")
	}
	if err := format.Save(m.D.MCP, path, servers); err != nil {
		return err
	}
	m.Log.Debugf("saved %d MCPs for agent '%s' in scope %s", len(servers), m.agent(), scope)
	return nil
}

func scopeDebug(scope model.ResourceScope) string {
	if scope == model.ProjectOnly {
		return "ProjectOnly"
	}
	return "GlobalOnly"
}

// mutate is one read, check, change and write under the mutation lock.
func (m *Manager) mutate(check func([]model.McpServer) error,
	change func([]model.McpServer) ([]model.McpServer, error)) error {
	if m.MCPPath() != "" {
		guard, err := lock.AcquireConfig("MCP write", m.Root)
		if err != nil {
			return err
		}
		defer guard.Release()
	}
	current, err := m.readMCPs()
	if err != nil {
		return err
	}
	m.Res.Mcps = current
	if check != nil {
		if err := check(current); err != nil {
			return err
		}
	}
	next, err := change(slices.Clone(current))
	if err != nil {
		return err
	}
	if err := m.saveMCPs(next); err != nil {
		return err
	}
	m.Res.Mcps = next
	return nil
}

// AddExactMCP creates a server only when every field survives a reload.
func (m *Manager) AddExactMCP(server model.McpServer) error {
	if m.supportsMCP() && (server.Timeout != nil || format.FitOf(m.D, server) != format.Exact) {
		return m.unsupported("add without losing fields", "MCP server")
	}
	return m.AddMCP(server)
}

// AddMCP creates a server, dropping what the dialect cannot hold.
func (m *Manager) AddMCP(server model.McpServer) error {
	if !m.supportsMCP() {
		return m.unsupported("add", "MCP server")
	}
	return m.mutate(nil, func(servers []model.McpServer) ([]model.McpServer, error) {
		if indexMCP(servers, server.Name) >= 0 {
			return nil, model.ResourceExists("MCP server", server.Name)
		}
		m.Log.Debugf("adding MCP '%s' for agent '%s'", server.Name, m.agent())
		return append(servers, server), nil
	})
}

// UpdateMCP edits the server as it is on disk now and returns what was written.
// change may rename it, unless that would lose native fields.
func (m *Manager) UpdateMCP(name string, change func(*model.McpServer) error) (model.McpServer, error) {
	var updated model.McpServer
	if !m.supportsMCP() {
		return updated, m.unsupported("update", "MCP server")
	}
	err := m.mutate(nil, func(servers []model.McpServer) ([]model.McpServer, error) {
		i := indexMCP(servers, name)
		if i < 0 {
			return nil, model.ResourceNotFound("MCP server", name)
		}
		updated = servers[i]
		updated.Transport.Env = maps.Clone(updated.Transport.Env)
		updated.Transport.Headers = maps.Clone(updated.Transport.Headers)
		if err := change(&updated); err != nil {
			return nil, err
		}
		renamed := updated.Name != name
		if renamed && indexMCP(servers, updated.Name) >= 0 {
			return nil, model.ResourceExists("MCP server", updated.Name)
		}
		if updated.Timeout != nil || format.FitOf(m.D, updated) != format.Exact {
			return nil, m.unsupported("update without losing fields", "MCP server")
		}
		if renamed {
			// A serializer merges native fields by entry name, so a new name
			// would drop what McpServer does not hold.
			content, err := paths.ReadFile(m.MCPPath())
			if err != nil {
				return nil, model.IOError(err)
			}
			extra, err := format.UnmanagedSourceFields(m.D.MCP, servers[i], string(content))
			if err != nil {
				return nil, err
			}
			if extra {
				return nil, model.InvalidConfig("MCP server '" + name + "' has unmanaged native fields that cannot be preserved by renaming it")
			}
		}
		m.Log.Debugf("updating MCP '%s' for agent '%s'", name, m.agent())
		servers[i] = updated
		return servers, nil
	})
	return updated, err
}

// RemoveMCP previews or removes a server. check runs on the fresh list, under
// the lock when removing.
func (m *Manager) RemoveMCP(name string, dryRun bool, check func([]model.McpServer) error) (Removal, error) {
	var none Removal
	if !m.supportsMCP() {
		return none, m.unsupported("remove", "MCP server")
	}
	if dryRun {
		current, err := m.readMCPs()
		if err != nil {
			return none, err
		}
		m.Res.Mcps = current
		if indexMCP(current, name) < 0 {
			return none, model.ResourceNotFound("MCP server", name)
		}
		if check != nil {
			if err := check(current); err != nil {
				return none, err
			}
		}
		return Removal{}, nil
	}
	m.Log.Debugf("removing MCP '%s' for agent '%s'", name, m.agent())
	err := m.mutate(check, func(servers []model.McpServer) ([]model.McpServer, error) {
		i := indexMCP(servers, name)
		if i < 0 {
			return nil, model.ResourceNotFound("MCP server", name)
		}
		return slices.Delete(servers, i, i+1), nil
	})
	if err != nil {
		return none, err
	}
	return Removal{Executed: true}, nil
}

// RemoveMCPSparing is a direct delete: agents outside requested, which holds
// every agent this request removes from, must not lose a shared file.
func (m *Manager) RemoveMCPSparing(name string, dryRun bool, requested []model.AgentType) (Removal, error) {
	if !slices.Contains(requested, m.D.ID) {
		return Removal{}, model.InvalidConfig("removal request does not include the target agent")
	}
	return m.RemoveMCP(name, dryRun, func(current []model.McpServer) error {
		if indexMCP(current, name) < 0 {
			return nil
		}
		return ensureDeleteSpares(m.D.ID, m.Root, requested)
	})
}

// SetMCPEnabled flips a server's toggle.
func (m *Manager) SetMCPEnabled(name string, enabled bool) error {
	if !m.D.MCPEnableDisable {
		verb := "disable"
		if enabled {
			verb = "enable"
		}
		return m.unsupported(verb, "MCP server")
	}
	return m.mutate(nil, func(servers []model.McpServer) ([]model.McpServer, error) {
		i := indexMCP(servers, name)
		if i < 0 {
			return nil, model.ResourceNotFound("MCP server", name)
		}
		m.Log.Debugf("setting MCP '%s' enabled=%t for agent '%s'", name, enabled, m.agent())
		servers[i].Enabled = enabled
		return servers, nil
	})
}

// IsNotFound reports the refusal a removal turns into "already gone".
func IsNotFound(err error) bool {
	var coded *model.Error
	return errors.As(err, &coded) && coded.Code == model.CodeResourceNotFound
}
