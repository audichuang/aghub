package api

import (
	"context"
	"os"
	"testing"
)

// Drives the typed client against a real aghub-api over a throwaway home, which
// it writes to:
//
//	scripts/real-api.sh bash -c 'AGHUB_TEST_API=$API go test ./internal/api -run Live -v'
func TestLive(t *testing.T) {
	base := os.Getenv("AGHUB_TEST_API")
	if base == "" {
		t.Skip("AGHUB_TEST_API is not set")
	}
	c, ctx := New(base+"/api/v1"), context.Background()
	check := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else {
			t.Log("ok", name)
		}
	}
	read := func(name string, fn func() (any, error)) {
		t.Helper()
		_, err := fn()
		check(name, err)
	}

	read("agents", func() (any, error) { return c.ListAgents(ctx) })
	read("availability", func() (any, error) { return c.AgentAvailability(ctx) })
	read("disabled", func() (any, error) { return c.DisabledAgents(ctx) })
	read("set disabled", func() (any, error) { return c.SetDisabledAgents(ctx, nil) })
	read("coverage", func() (any, error) { return c.SkillCoverage(ctx, "", "") })
	skills, err := c.ListSkills(ctx, "", "", false)
	check("skills", err)
	for _, s := range skills {
		if s.Name != "pdf" || s.Agent == nil || s.SourcePath == nil {
			continue
		}
		read("holders", func() (any, error) { return c.SkillHolders(ctx, s.Name, "", "") })
		read("skill", func() (any, error) { return c.GetSkill(ctx, *s.Agent, s.Name, "", "") })
		read("content", func() (any, error) { return c.SkillContent(ctx, *s.SourcePath, "", "") })
		read("tree", func() (any, error) { return c.SkillTree(ctx, *s.SourcePath, "", "") })
		break
	}
	read("global lock", func() (any, error) { return c.GlobalSkillLock(ctx) })
	read("project lock", func() (any, error) { return c.ProjectSkillLock(ctx, os.TempDir()) })
	read("usage", func() (any, error) { return c.SkillUsage(ctx) })
	read("withheld", func() (any, error) { return c.WithheldSkills(ctx, "", "") })
	read("sources", func() (any, error) { return c.SkillSources(ctx, "", "") })
	read("check updates", func() (any, error) { return c.CheckSkillUpdates(ctx, "", "", true, "") })
	read("repair preview", func() (any, error) { return c.RepairSkills(ctx, RepairRequest{Scope: "global", DryRun: true}) })

	created := "live-skill"
	read("create skill", func() (any, error) {
		return c.CreateSkill(ctx, "claude", CreateSkillRequest{Name: created, Description: new("d")}, "")
	})
	read("reconcile skill", func() (any, error) {
		return c.ReconcileSkill(ctx, ReconcileRequest{Source: ResourceLocatorDto{Agent: "claude", Scope: "global", Name: created}, Added: &[]string{"codex"}})
	})
	read("delete skill", func() (any, error) {
		return c.DeleteSkill(ctx, "claude", created, "", "", true, nil)
	})

	for _, transport := range []TransportDto{
		{Type: "stdio", Command: "true"},
		{Type: "streamable_http", URL: "http://127.0.0.1:1/mcp"},
	} {
		name := "live-" + transport.Type
		read("create mcp "+transport.Type, func() (any, error) {
			return c.CreateMcp(ctx, "claude", "global", CreateMcpRequest{Name: name, Transport: transport}, "")
		})
		read("toggle mcp", func() (any, error) {
			return c.UpdateMcp(ctx, name, "claude", "global", UpdateMcpRequest{Enabled: new(true)}, "")
		})
		check("delete mcp", c.DeleteMcp(ctx, name, "claude", "global", "", nil))
	}
	read("mcps", func() (any, error) { return c.ListMcps(ctx, "all", "") })
	read("create sub-agent", func() (any, error) {
		return c.CreateSubAgent(ctx, "claude", "global", CreateSubAgentRequest{Name: "live-sub", Description: "d", Instruction: "i"}, "")
	})
	read("sub-agents", func() (any, error) { return c.ListAllSubAgents(ctx, "", "") })
	check("delete sub-agent", c.DeleteSubAgent(ctx, "live-sub", "claude", "global", ""))

	read("editors", func() (any, error) { return c.ListCodeEditors(ctx) })
	read("providers", func() (any, error) { return c.ListProviders(ctx) })
	read("presets", func() (any, error) { return c.ListProviderPresets(ctx) })
	read("claude state", func() (any, error) { return c.ClaudeState(ctx) })
	read("codex state", func() (any, error) { return c.CodexState(ctx) })
	// An isolated home may have no plugin manager; only a refused answer is ok.
	if _, err := c.ListPlugins(ctx); err != nil && !IsStatus(err, 500) {
		t.Error("plugins:", err)
	}
	read("plugin cli", func() (any, error) { return c.PluginCliStatus(ctx) })

	_, err = c.GetSkill(ctx, "claude", "no-such-skill", "", "")
	if !IsStatus(err, 404) || ErrorCode(err) == "" {
		t.Errorf("a missing skill answered %v (code %q)", err, ErrorCode(err))
	}
}
