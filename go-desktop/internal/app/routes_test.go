package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestRoutes(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	at := func(path, want, text string) {
		t.Helper()
		m.Navigate(path)
		if err := m.Settle(tt, nil); err != nil {
			t.Fatal(err)
		}
		if m.Location() != want {
			t.Errorf("%s ends at %s, want %s", path, m.Location(), want)
		}
		if text != "" && !tt.HasText(text) {
			t.Errorf("%s does not show %q: %q", path, text, tt.Texts())
		}
	}
	for path, title := range map[string]string{
		"/mcp?server=github": "mcpServers", "/inference-providers": "inferenceProviders", "/sub-agents": "subAgents",
		"/coverage": "coverage", "/cc-plugins": "claudeCodePlugins", "/settings?tab=skills": "settings",
		"/skills-sh": "skillsSh", "/skills-sh/search?q=pdf": "skillsSh",
	} {
		at(path, path, m.t.T(title))
	}
	at("/skills-sh/search?q=p", "/skills-sh", "Not ported yet")
	// The default is the first page the sidebar shows, as in the React app.
	at("/", "/mcp", "Not ported yet")
	at("/nowhere", "/mcp", "Not ported yet")
	at("/skills?skill=docx", "/skills?skill=docx", "anthropics/skills")
	if m.Selected() != "docx" {
		t.Errorf("?skill= selected %q", m.Selected())
	}
	if err := tt.Click("aghub-cli"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Location() != "/skills?skill=aghub-cli" {
		t.Errorf("a selection is at %s", m.Location())
	}
}

func TestSidebarAndProjects(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Settle(tt, nil); err != nil {
			t.Fatal(err)
		}
	}
	items := logic.DefaultSidebarItems()
	for i := range items {
		items[i].Visible = items[i].ID == "skills" || items[i].ID == "coverage"
	}
	do(m.env.Store.SaveSidebarItems(items))
	m.env.Queries.Invalidate(nil, true)
	do(nil)
	if tt.HasText(m.t.T("mcpServers")) || !tt.HasText(m.t.T("coverage")) {
		t.Errorf("hidden pages show: %q", tt.Texts())
	}
	m.Navigate("/")
	do(nil)
	if first := logic.DefaultSidebarHref(items); m.Location() != first {
		t.Errorf("the default is %s, want %s", m.Location(), first)
	}

	project, err := m.env.Store.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
	do(err)
	m.env.Queries.ProjectsChanged(logic.LocalConnectionID)
	do(nil)
	do(tt.Click("demo-app"))
	if m.Location() != "/projects/"+project.ID {
		t.Errorf("the project is at %s", m.Location())
	}

	// A project scope reads that project; an unknown one reads nothing, never
	// the global skills.
	m.Navigate("/skills?" + "scope=project%3A%2FUsers%2Fdemo%2Fdemo-app")
	do(nil)
	if m.scope != (scopeKey{"project", "/Users/demo/demo-app"}) {
		t.Errorf("scope %+v", m.scope)
	}
	m.Navigate("/skills?scope=project%3A%2Fnowhere")
	do(nil)
	if m.scope.ready() || len(m.skills) != 0 || tt.HasText("anthropics/skills") {
		t.Errorf("unknown project: %+v, %d skills", m.scope, len(m.skills))
	}
	// Back on the global scope the list and the detail are read again.
	m.Navigate("/skills")
	do(nil)
	if !tt.HasText("anthropics/skills") || !tt.HasText("位置 (2)") {
		t.Errorf("back on the global scope: %q", tt.Texts())
	}

	m.Navigate("/settings")
	do(nil)
	do(tt.Click(m.t.T("actions")))
	do(tt.Click(m.t.T("remove")))
	if left, err := m.env.Store.Projects(logic.LocalConnectionID); err != nil || len(left) != 0 || tt.HasText("demo-app") {
		t.Errorf("after removing: %v %v, %q", left, err, tt.Texts())
	}

	other, err := m.env.Store.AddProject(logic.LocalConnectionID, "other-app", "/Users/demo/other-app")
	do(err)
	m.env.Queries.ProjectsChanged(logic.LocalConnectionID)
	do(nil)
	do(tt.Click(m.t.T("projects")))
	if tt.HasText(other.Name) {
		t.Error("the project list did not close")
	}
}

func TestShortcutOpensSettings(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	mod := ui.Ctrl
	if isDarwin {
		mod = ui.Super
	}
	tt.Key(mod, ui.KeyComma)
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	if m.Location() != "/settings" {
		t.Errorf("at %s", m.Location())
	}
}
