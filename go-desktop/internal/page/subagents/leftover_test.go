package subagents_test

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// gone makes the next reading of the list find no sub-agent.
func (s screen) gone() {
	s.t.Helper()
	s.Stub.Set(stub.Options{Page: "subagents", Empty: true})
	s.Env.Queries.SubAgentsWritten()
	s.shows(t9n.T("noSubAgents"))
}

func TestInstructionStaysOpen(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.click("code-reviewer")
	s.click(t9n.T("subAgentInstruction"))
	s.shows("Report only defects")
	s.click("test-writer")
	s.shows("Write the test that fails")
	// One without an instruction has no accordion to keep.
	s.click("scratch")
	s.click("test-writer")
	if s.HasText("Write the test that fails") {
		t.Errorf("it opened again: %q", s.Texts())
	}
	// Nor has the edit form.
	s.click(t9n.T("subAgentInstruction"))
	s.click(t9n.T("editSubAgent"))
	s.press(t9n.T("cancel"))
	s.shows(t9n.T("addToAgent"))
	if s.HasText("Write the test that fails") {
		t.Errorf("open after editing: %q", s.Texts())
	}
}

func TestGoneWhileEditing(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.click("test-writer")
	s.click(t9n.T("editSubAgent"))
	s.fill(t9n.T("subAgentName"), "half-typed")
	s.gone()
	if got := s.value(t9n.T("subAgentName")); got != "half-typed" {
		t.Errorf("the input went: %q", got)
	}
}

func TestGoneWhileShown(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.click("test-writer")
	s.shows(t9n.T("addToAgent"))
	s.gone()
	s.shows(t9n.T("noSubAgentsDescription"))
	if s.HasText(t9n.T("addToAgent")) {
		t.Errorf("the detail stays: %q", s.Texts())
	}
}

// A row's outcome is an icon, which only its accessible name says.
func TestOutcomeIconsAreNamed(t *testing.T) {
	s := open(t, stub.Options{}, nil, answer("POST", "reconcile", "reconcile.partial"))
	s.click("code-reviewer")
	s.press(t9n.T("addToAgent"))
	s.pick("Claude Code")
	s.press(t9n.T("applyChanges"))
	s.shows(t9n.T("agentChangesFailed", "success", 1, "failed", 1))
	rows := map[string]string{}
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleCheckBox {
			rows[n.Name] = n.Description
		}
	}
	// reconcile.partial: Claude Code is refused, Codex done.
	if got := rows["Claude Code"]; !strings.Contains(got, t9n.T("unknownError")) || !strings.Contains(got, "Permission denied (os error 13)") {
		t.Errorf("Claude Code says %q", got)
	}
	if got := rows["Codex"]; !strings.Contains(got, t9n.T("done")) {
		t.Errorf("Codex says %q", got)
	}
}

func TestCreatedAfterCancelStays(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("POST", "sub-agents"))
	s.form()
	s.press(t9n.T("createSubAgent"))
	s.press(t9n.T("cancel"))
	s.wrote(1)
	s.net.Release()
	s.shows(t9n.T("subAgentCreated"))
	s.Settle(t)
	s.shows(t9n.T("noSubAgentsDescription"))
	if s.HasText(t9n.T("addToAgent")) {
		t.Errorf("it opened the new one: %q", s.Texts())
	}
}

func TestSavedAfterLeavingStays(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("PUT", "sub-agents"))
	s.click("test-writer")
	s.click(t9n.T("editSubAgent"))
	s.fill(t9n.T("subAgentDescription"), "Changed.")
	s.press(t9n.T("save"))
	s.wrote(1)
	s.click("code-reviewer")
	s.net.Release()
	s.shows(t9n.T("subAgentUpdated"))
	s.Settle(t)
	s.shows("Reviews a diff for correctness before it is merged.")
}
