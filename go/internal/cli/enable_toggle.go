package cli

import (
	"fmt"

	"github.com/audichuang/aghub/go/internal/manage"
)

// runToggle is enable and disable; both take MCP servers only.
func runToggle(c *Context, name string, enabled bool) error {
	doing, done := "Disabling", "disabled"
	if enabled {
		doing, done = "Enabling", "enabled"
	}
	write := func(c *Context, m *manage.Manager) (outcome, error) {
		c.Log().Debugf("%s MCP server: %s", doing, name)
		if err := m.SetMCPEnabled(name, enabled); err != nil {
			return outcome{}, err
		}
		c.Log().Debugf("MCP server %s successfully", done)
		payload := struct {
			Enabled bool   `json:"enabled"`
			Name    string `json:"name"`
			Type    string `json:"type"`
		}{enabled, name, "mcp"}
		return outcome{payload, fmt.Sprintf("%s mcp '%s'\n", done, name)}, nil
	}
	if !c.AgentList {
		return runSingle(c, write)
	}
	return runListed(c, true, nil, write)
}
