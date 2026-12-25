package e2e_test

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// What a keyboard or a screen reader needs, on the whole app: every control has
// a name, and a dialog gives the focus back to what opened it.
func TestKeyboardAndNames(t *testing.T) {
	// Kept in the master store and granted, so the detail shows its symlink.
	master := at(".aghub", "kb-skill")
	seed(t, at(".aghub", "kb-skill", "SKILL.md"), "---\nname: kb-skill\ndescription: A.\n---\n\n# kb-skill\n")
	link := at(".claude", "skills", "kb-skill")
	agent := at(".claude", "agents", "kb-agent.md")
	seed(t, at(".claude.json"), `{"mcpServers":{"kb-server":{"type":"stdio","command":"true"}}}`)
	seed(t, agent, "---\nname: kb-agent\ndescription: Walks.\n---\n\nWalk.\n")
	seed(t, at(".claude", "skills", ".keep"), "")
	if err := os.Symlink(master, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, p := range []string{link, master, agent, at(".claude.json")} {
			os.RemoveAll(p)
		}
	})
	w := open(t)
	named := func(where string) {
		t.Helper()
		for _, a := range w.AccessAll() {
			if (a.Focusable || a.Role == ui.RoleListItem || a.Role == ui.RoleButton) && a.Name == "" {
				t.Errorf("%s: a control with no name: role %v at %v", where, a.Role, a.Bounds)
			}
		}
	}
	for _, p := range []string{"/skills", "/mcp", "/sub-agents", "/coverage", "/settings?tab=appearance"} {
		w.go_(p)
		named(p)
	}
	for _, d := range []struct{ path, pick, open string }{
		{"/skills", "kb-skill", "manageTags"},
		{"/skills", "kb-skill", "deleteSkill"},
		{"/skills", "kb-skill", "manageAgents"},
		{"/skills", "kb-skill", "transfer"},
		{"/mcp", "kb-server", "deleteTooltip"},
		{"/mcp", "kb-server", "addToAgent"},
		{"/sub-agents", "kb-agent", "deleteSubAgent"},
		{"/settings?tab=logs", "", "logRotationSettings"},
		{"/skills", "", "addSkill"},
	} {
		w.go_(d.path)
		if d.pick != "" {
			w.click(d.pick)
			named(d.path + " with " + d.pick)
		}
		name := tr.T(d.open)
		if err := w.Focus(name); err != nil {
			t.Fatalf("%s: %v", d.open, err)
		}
		w.settle()
		w.Key(0, ui.KeyEnter)
		w.settle()
		named(d.open + " dialog")
		w.Key(0, ui.KeyEscape)
		w.settle()
		if !w.Focused(name) {
			t.Errorf("%s: the focus did not come back to what opened it", d.open)
		}
	}
}
