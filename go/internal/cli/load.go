package cli

import (
	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// Log writes the -v commentary and warnings.
func (c *Context) Log() output.Log { return output.Log{W: c.Stderr, Verbose: c.Verbose} }

// contextual is a headline over the error that caused it.
type contextual struct {
	msg string
	err error
}

func (e contextual) Error() string { return e.msg + ": " + e.err.Error() }
func (e contextual) Unwrap() error { return e.err }

// loadAgent reads the single agent of a get or describe.
func loadAgent(c *Context) (*agents.Descriptor, load.Resources, error) {
	log, root := c.Log(), c.Scope.ProjectRoot()
	d := agents.Get(c.Agents.List[0])
	log.Debugf("Resource scope: %s", load.ScopeName(c.Scope.Kind()))
	if root != "" {
		log.Debugf("Project root: %s", root)
	}
	log.Debugf("Config manager created")
	written := model.ProjectOnly
	if c.Scope.WritesGlobal() {
		written = model.GlobalOnly
	}
	if path := d.MCPPath(root, written); path != "" {
		log.Debugf("Config file: %s", path)
	}
	log.Debugf("Loading configuration...")
	r, err := load.Load(d, root, c.Scope.Kind(), log)
	if err != nil {
		return d, r, contextual{"Failed to load config", err}
	}
	log.Debugf("Configuration loaded successfully")
	return d, r, nil
}

// ensureSubAgents refuses an agent that has no sub-agents at all.
func ensureSubAgents(d *agents.Descriptor) error {
	if d.SubAgents == nil {
		return model.Unsupported("Cannot mutate sub-agent for " + string(d.ID) + " agent")
	}
	return nil
}
