package project_test

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// globalOnly is a roster in which Cursor is in use and keeps no project servers.
func globalOnly(t *testing.T) []stub.SubagentsRule {
	t.Helper()
	var roster []api.AgentInfo
	if err := json.Unmarshal([]byte(stub.ProjectSharedFixture("agents")), &roster); err != nil {
		t.Fatal(err)
	}
	var found []api.AgentAvailabilityDto
	if err := json.Unmarshal([]byte(stub.ProjectSharedFixture("availability")), &found); err != nil {
		t.Fatal(err)
	}
	cursor := slices.IndexFunc(roster, func(a api.AgentInfo) bool { return a.ID == "cursor" })
	roster[cursor].Capabilities.MCP.Scopes.Project = false
	for i := range found {
		found[i].IsAvailable = true
	}
	answer := func(path string, v any) stub.SubagentsRule {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return stub.SubagentsRule{Method: "GET", Path: path, Status: 200, Body: string(b)}
	}
	return []stub.SubagentsRule{
		answer("/agents/availability", found), {Method: "GET", Path: "/agents/"}, answer("/agents", roster),
	}
}

func TestManageAgentsOffersThoseOfTheProject(t *testing.T) {
	h := open(t, "", stub.Options{}, globalOnly(t)...)
	h.click("postgres")
	h.button(h.tr("addToAgent"))
	h.shows(h.tr("selectAgentsForMcp"), "Codex")
	h.hides("Cursor")
}

func TestCopyOffersTheGlobalScopeAndOtherProjects(t *testing.T) {
	h := open(t, "", stub.Options{}, globalOnly(t)...)
	h.click("postgres")
	h.button(h.tr("transfer"))
	h.click(h.tr("selectScopePlaceholder"))
	// The page's own project is not a destination; its name is in the sidebar
	// and the header alone.
	h.shows(h.tr("globalScope"), "other-app")
	h.click("other-app")
	h.shows(h.tr("selectAgentsForCopy", "destination", "other-app"), "Codex")
	h.hides("Cursor")
	h.click("other-app")
	h.click(h.tr("globalScope"))
	h.shows(h.tr("selectAgentsForCopy", "destination", h.tr("globalScope")), "Cursor")
	h.click("Codex")
	h.button(h.tr("transfer"))
	h.wrote(`POST /mcps/transfer {"source":{"agent":"claude","scope":"project","project_root":"` + root + `","name":"postgres"},"destinations":[{"agent":"codex","scope":"global","project_root":null}]}`)
}

// What the sub-agent's panel held goes with it, as React makes it anew.
func TestLeavingForgetsTheSubAgent(t *testing.T) {
	for name, leave := range map[string]func(harness){
		"a create form": func(h harness) { h.add("manualCreation") },
		"a server":      func(h harness) { h.click("postgres") },
	} {
		t.Run(name, func(t *testing.T) {
			h := open(t, "", stub.Options{})
			h.click("code-reviewer")
			h.click(h.tr("subAgentInstruction"))
			h.shows("Read the diff and report problems.")
			leave(h)
			h.click("code-reviewer")
			h.shows(h.tr("subAgentInstruction"))
			h.hides("Read the diff and report problems.")
		})
	}
}
