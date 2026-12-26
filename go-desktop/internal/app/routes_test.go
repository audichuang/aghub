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
	at := func(path, want string) {
		t.Helper()
		m.Navigate(path)
		if err := m.Settle(tt, nil); err != nil {
			t.Fatal(err)
		}
		if m.Location() != want {
			t.Errorf("%s ends at %s, want %s", path, m.Location(), want)
		}
	}
	// Staying there is the proof: a path no route takes goes to the default
	// page. What the pages show is for their own tests, so that porting one
	// needs no edit here.
	for _, path := range []string{
		"/mcp?server=github", "/inference-providers", "/sub-agents", "/coverage", "/cc-plugins",
		"/settings?tab=skills", "/skills-sh", "/skills-sh/search?q=pdf",
	} {
		at(path, path)
	}
	at("/skills-sh/search?q=p", "/skills-sh")
	// The default is the first page the sidebar shows, as in the React app.
	at("/", "/mcp")
	at("/nowhere", "/mcp")
	at("/skills?skill=docx", "/skills?skill=docx")
	if m.Selected() != "docx" || !tt.HasText("anthropics/skills") {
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

// inSidebar finds a control of the sidebar by its name: a page may well show one
// of the same name.
func inSidebar(tt *ui.Tester, name string) (ui.Point, bool) {
	for _, n := range tt.AccessAll() {
		if n.Focusable && n.Name == name && n.Bounds.W > 0 && n.Bounds.X+n.Bounds.W <= 240 {
			return n.Bounds.Center(), true
		}
	}
	return ui.Point{}, false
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
	shows := func(name string) bool { _, ok := inSidebar(tt, name); return ok }
	click := func(name string) {
		t.Helper()
		p, ok := inSidebar(tt, name)
		if !ok {
			t.Fatalf("no %q in the sidebar: %q", name, tt.Texts())
		}
		tt.ClickAt(p)
		do(nil)
	}
	items := logic.DefaultSidebarItems()
	for i := range items {
		items[i].Visible = items[i].ID == "skills" || items[i].ID == "coverage"
	}
	do(m.env.Store.SaveSidebarItems(items))
	m.env.Queries.Invalidate(nil, true)
	do(nil)
	if shows(m.t.T("mcpServers")) || !shows(m.t.T("coverage")) {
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
	click("demo-app")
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
	click(m.t.T("actions"))
	remove, ok := tt.AccessByRole(ui.RoleMenuItem, m.t.T("remove"))
	if !ok {
		t.Fatalf("the project's menu did not open: %q", tt.Texts())
	}
	tt.ClickAt(remove.Bounds.Center())
	do(nil)
	if left, err := m.env.Store.Projects(logic.LocalConnectionID); err != nil || len(left) != 0 || shows("demo-app") {
		t.Errorf("after removing: %v %v, %q", left, err, tt.Texts())
	}

	other, err := m.env.Store.AddProject(logic.LocalConnectionID, "other-app", "/Users/demo/other-app")
	do(err)
	m.env.Queries.ProjectsChanged(logic.LocalConnectionID)
	do(nil)
	if !shows(other.Name) {
		t.Fatalf("the added project does not show: %q", tt.Texts())
	}
	click(m.t.T("projects"))
	if shows(other.Name) {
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
