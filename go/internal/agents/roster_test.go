package agents

import (
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

func TestRosterMatchesModel(t *testing.T) {
	var ids []model.AgentType
	for _, d := range All {
		ids = append(ids, d.ID)
		if d.DisplayName == "" || d.DataDir == nil {
			t.Errorf("%s: incomplete descriptor", d.ID)
		}
		if (d.MCP == nil) != (d.MCPGlobalPath == nil && d.MCPProjectPath == nil) {
			t.Errorf("%s: MCP dialect and MCP paths disagree", d.ID)
		}
	}
	if !slices.Equal(ids, model.AllAgents) {
		t.Errorf("descriptor order %v != model roster %v", ids, model.AllAgents)
	}
}
