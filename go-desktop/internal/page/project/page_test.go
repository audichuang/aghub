package project_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const (
	root      = "/Users/demo/demo-app"
	inProject = "project_root=%2FUsers%2Fdemo%2Fdemo-app"
	longSkill = "資料庫遷移檢查清單-for-the-very-long-quarterly-release-process-and-rollback"
)

type harness struct {
	pagetest.Page
	t   *testing.T
	net *stub.SubagentsNet
	id  string
}

// open shows the page of the seeded project, at what query of its address.
func open(t *testing.T, query string, o stub.Options, rules ...stub.SubagentsRule) harness {
	t.Helper()
	net := stub.NewSubagentsNet(nil, rules...)
	was := http.DefaultTransport
	http.DefaultTransport = net
	t.Cleanup(func() { http.DefaultTransport = was })
	var id string
	p := pagetest.Open(t, "/", project.View, o, func(s *store.Store) error {
		added, err := s.AddProject(logic.LocalConnectionID, "demo-app", root)
		if err != nil {
			return err
		}
		id = added.ID
		_, err = s.AddProject(logic.LocalConnectionID, "other-app", "/Users/demo/other-app")
		return err
	})
	h := harness{p, t, net, id}
	p.Env.Go("/projects/" + id + query)
	if o.Delay > 0 {
		p.Advance(200 * time.Millisecond)
		return h
	}
	p.Settle(t)
	return h
}

func (h harness) tr(key string, args ...any) string { return h.Env.T.T(key, args...) }

func (h harness) click(label string) {
	h.t.Helper()
	if err := h.Click(label); err != nil {
		h.t.Fatalf("%v\n%q", err, h.Texts())
	}
	h.Settle(h.t)
}

// button presses the last enabled button named name: a dialog draws over what
// has the same name.
func (h harness) button(name string) {
	h.t.Helper()
	h.press(name)
	h.Settle(h.t)
}

// press is button without waiting for what it starts.
func (h harness) press(name string) {
	h.t.Helper()
	all := h.AccessAll()
	for i := len(all) - 1; i >= 0; i-- {
		a := all[i]
		if a.Name == name && a.Role == ui.RoleButton && !a.Disabled {
			h.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
			return
		}
	}
	h.t.Fatalf("no button %q: %q", name, h.Texts())
}

// until advances the window until done, for what no query of the page answers,
// and reports whether it did.
func (h harness) until(done func() bool) bool {
	for deadline := time.Now().Add(10 * time.Second); ; {
		if done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		h.Advance(20 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
}

// control presses the element of that name and role.
func (h harness) control(name string, role ui.AccessRole) {
	h.t.Helper()
	for _, a := range h.AccessAll() {
		if a.Name == name && a.Role == ui.AccessRole(role) {
			h.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
			h.Settle(h.t)
			return
		}
	}
	h.t.Fatalf("no %v %q: %q", role, name, h.Texts())
}

func (h harness) disabled(name string) bool {
	h.t.Helper()
	all := h.AccessAll()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Name == name && all[i].Role == ui.RoleButton {
			return all[i].Disabled
		}
	}
	h.t.Fatalf("no button %q: %q", name, h.Texts())
	return false
}

func (h harness) shows(want ...string) {
	h.t.Helper()
	for _, w := range want {
		if !h.until(func() bool { return strings.Contains(strings.Join(h.Texts(), "\n"), w) }) {
			h.t.Errorf("%q is not shown: %q", w, h.Texts())
		}
	}
}

func (h harness) hides(not ...string) {
	h.t.Helper()
	for _, text := range h.Texts() {
		if slices.Contains(not, text) {
			h.t.Errorf("%q is shown: %q", text, h.Texts())
		}
	}
}

func (h harness) wrote(want ...string) {
	h.t.Helper()
	sent := func() []string {
		return slices.DeleteFunc(h.net.Writes(), func(w string) bool { return strings.Contains(w, `"dry_run":true`) })
	}
	h.until(func() bool { return len(sent()) >= len(want) })
	got := sent()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		h.t.Errorf("wrote\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestShowsTheProjectsOwn(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.shows("postgres", "deploy", longSkill, "發版前檢查員", "demo-app", h.tr("selectResourceToView"),
		h.tr("skillLayoutOutdatedTitle"), "acme/project-skills")
	// What the global scope has is not the project's.
	h.hides("github", "pdf", "global-helper")
}

func TestLoadingFailureAndEmpty(t *testing.T) {
	h := open(t, "", stub.Options{Delay: time.Minute})
	h.hides(h.tr("noProjectResources"), "postgres", "deploy")

	h = open(t, "", stub.Options{Fail: true})
	h.shows(h.tr("errorBoundaryTitle"), "status code 500")
	h.hides(h.tr("noProjectResources"))
	h.Stub.Set(stub.Options{Page: "project"})
	h.button(h.tr("retry"))
	h.shows("postgres", "deploy")

	h = open(t, "", stub.Options{Empty: true})
	h.shows(h.tr("noProjectResources"), h.tr("selectResourceToView"))
	h.hides(h.tr("skillLayoutReview"))
}

func (h harness) has(text string) bool {
	return strings.Contains(strings.Join(h.Texts(), "\n"), text)
}

// A list that cannot be read takes nothing but itself away.
func TestOneListFails(t *testing.T) {
	for _, c := range []struct{ path, name, lost, kept, other string }{
		{"all/mcps", "mcpServers", "postgres", "deploy", "code-reviewer"},
		{"all/skills", "skills", "deploy", "postgres", "code-reviewer"},
		{"all/sub-agents", "subAgents", "code-reviewer", "postgres", "deploy"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := open(t, "", stub.Options{}, stub.SubagentsRule{Method: "GET", Path: c.path, Status: 500, Body: `{"error":"disk on fire"}`})
			h.shows(h.tr(c.name)+": disk on fire", c.kept, c.other, h.tr("skillLayoutOutdatedTitle"), h.tr("selectResourceToView")) //keys: mcpServers skills subAgents
			if h.has(c.lost) {
				t.Errorf("%q is shown: %q", c.lost, h.Texts())
			}
			h.click(c.kept)
			if got := h.Env.Router.Query("resource"); got == "" {
				t.Error("what was read cannot be chosen")
			}
			// Reading it again leaves a form that is being filled in.
			h.add("manualCreation")
			h.into(h.tr("name"), "half-typed")
			h.net.Set()
			h.button(h.tr("retry"))
			h.shows(c.lost, "half-typed")
			if h.has("disk on fire") {
				t.Error("the reason stayed")
			}
		})
	}
}

// With nothing else to list, a failed list is not an empty project.
func TestOneListFailsAndTheRestIsEmpty(t *testing.T) {
	h := open(t, "", stub.Options{Empty: true}, stub.SubagentsRule{Method: "GET", Path: "all/mcps", Status: 500, Body: `{"error":"disk on fire"}`})
	h.shows(h.tr("mcpServers") + ": disk on fire")
	h.hides(h.tr("noProjectResources"))
	h.add("manualCreation")
	h.shows(h.tr("createMcpServer"))
	h.net.Set()
	h.button(h.tr("retry"))
	h.shows(h.tr("noProjectResources"), h.tr("createMcpServer"))
}

// Without the lock the skills lose their sources, which is said.
func TestLockFails(t *testing.T) {
	h := open(t, "", stub.Options{}, stub.SubagentsRule{Method: "GET", Path: "lock/project", Status: 500, Body: `{"error":"lock is not JSON"}`})
	h.shows(h.tr("skills")+": lock is not JSON", "deploy")
	h.net.Set()
	h.button(h.tr("retry"))
	h.shows("acme/project-skills")
}

// Projects that cannot be read are not a project that is gone.
func TestProjectsUnreadable(t *testing.T) {
	var prefs *store.Store
	p := pagetest.Open(t, "/projects/nowhere", project.View, stub.Options{}, func(s *store.Store) error {
		prefs = s
		return s.Set("projects", "not a list")
	})
	h := harness{Page: p, t: t}
	h.shows(h.tr("errorBoundaryTitle"))
	h.hides(h.tr("projectNotFound"))
	if err := prefs.Set("projects", []any{}); err != nil {
		t.Fatal(err)
	}
	h.button(h.tr("retry"))
	h.shows(h.tr("projectNotFound"))
}

func TestUnknownProject(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.Env.Go("/projects/nowhere")
	h.Settle(t)
	h.shows(h.tr("projectNotFound"))
}

// A refresh that fails keeps what was read, and says why.
func TestFailedRefreshKeepsTheList(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.net.Set(stub.SubagentsRule{Method: "GET", Path: "all/skills", Status: 500, Body: `{"error":"disk on fire"}`})
	h.button(h.tr("refreshResources"))
	h.shows("disk on fire", "deploy", "postgres")
	h.net.Set()
	h.button(h.tr("retry"))
	h.hides("disk on fire")
}

const (
	postgres = `{"type":"stdio","command":"npx","args":["-y","@modelcontextprotocol/server-postgres","postgres://localhost/demo"],"env":null,"timeout":null}`
	target   = "?" + inProject + "&scope=project"
)

// into types text over what the field named label holds.
func (h harness) into(label, text string) {
	h.t.Helper()
	all := h.AccessAll()
	// The last: a dialog draws over a field of the same name.
	for i := len(all) - 1; i >= 0; i-- {
		if a := all[i]; a.Name == label && a.Role == ui.RoleTextField {
			h.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
			h.Key(ui.Super, ui.KeyA)
			h.Type(text)
			h.Settle(h.t)
			return
		}
	}
	h.t.Fatalf("no field %q: %q", label, h.Texts())
}

// down scrolls the panel to its foot, where the buttons of a long form are.
func (h harness) down() {
	h.Scroll(ui.Point{X: 800, Y: 600}, 0, 4000)
	h.Settle(h.t)
}

// add chooses item of the list's "+" menu.
func (h harness) add(item string) {
	h.t.Helper()
	h.click(h.tr("add"))
	h.click(h.tr(item))
}

// Every write of the server panels names the project, none the global scope.
func TestServerWritesGoToTheProject(t *testing.T) {
	t.Run("delete", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.click("postgres")
		h.button(h.tr("deleteTooltip"))
		h.button(h.tr("deleteMcpServer"))
		h.wrote(
			"DELETE /agents/claude/mcps/postgres?agents=claude%2Ccodex&confirm=true&"+inProject+"&scope=project",
			"DELETE /agents/codex/mcps/postgres-dev?agents=codex%2Cclaude&confirm=true&"+inProject+"&scope=project")
	})
	t.Run("edit", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.click("postgres")
		h.button(h.tr("editTooltip"))
		h.into(h.tr("command"), "bunx")
		h.down()
		h.button(h.tr("save"))
		body := `{"name":null,"transport":{"type":"stdio","command":"bunx","args":["-y","@modelcontextprotocol/server-postgres","postgres://localhost/demo"],"env":null,"timeout":null},"enabled":null,"timeout":null}`
		h.wrote("PUT /agents/claude/mcps/postgres"+target+" "+body, "PUT /agents/codex/mcps/postgres-dev"+target+" "+body)
		// What it runs changed, so the page asks for the saved server.
		if got := h.Env.Router.Query("resource"); !strings.Contains(got, "bunx") {
			t.Errorf("?resource= %q", got)
		}
	})
	t.Run("create", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.add("manualCreation")
		h.into(h.tr("name"), "docs")
		h.into(h.tr("command"), "npx")
		h.button(h.tr("create"))
		h.wrote("POST /mcps/batch" + target + ` {"agents":["claude"],"mcp":{"name":"docs","transport":{"type":"stdio","command":"npx","args":[],"env":null,"timeout":null},"timeout":null}}`)
		h.shows(h.tr("selectResourceToView"))
		h.hides(h.tr("createMcpServer"))
	})
	t.Run("import", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.add("importFromJson")
		h.into(h.tr("jsonConfig"), `{"mcpServers":{"docs":{"command":"npx"}}}`)
		h.button(h.tr("parseAndImport"))
		h.button(h.tr("confirm"))
		h.wrote("POST /agents/claude/mcps" + target + ` {"name":"docs","transport":{"type":"stdio","command":"npx","args":[],"env":null,"timeout":null},"timeout":null}`)
	})
	t.Run("manage agents", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.click("postgres")
		h.button(h.tr("addToAgent"))
		h.click("Codex")
		h.button(h.tr("applyChanges"))
		h.wrote(`POST /mcps/reconcile {"source":{"agent":"claude","scope":"project","project_root":"` + root + `","name":"postgres"},"added":null,"removed":["codex"],"confirm":true}`)
	})
	t.Run("copy", func(t *testing.T) {
		h := open(t, "", stub.Options{})
		h.click("postgres")
		h.button(h.tr("transfer"))
		h.click(h.tr("selectScopePlaceholder"))
		h.click("other-app")
		h.click("Codex")
		h.button(h.tr("transfer"))
		h.wrote(`POST /mcps/transfer {"source":{"agent":"claude","scope":"project","project_root":"` + root + `","name":"postgres"},"destinations":[{"agent":"codex","scope":"project","project_root":"/Users/demo/other-app"}]}`)
	})
}

// Choosing something else leaves a create form; its input is not kept, as in
// React.
func TestChoosingLeavesTheForm(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.add("manualCreation")
	h.shows(h.tr("createMcpServer"))
	h.click("postgres")
	h.shows("npx -y @modelcontextprotocol/server-postgres")
	h.hides(h.tr("createMcpServer"))
	h.add("createSubAgent")
	h.click("code-reviewer")
	h.shows("Reviews the change before it is merged.")
	h.hides(h.tr("createSubAgent"))
}

func TestSubAgentsOfTheProject(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("code-reviewer")
	h.shows("Reviews the change before it is merged.")
	h.button(h.tr("deleteSubAgent"))
	h.button(h.tr("deleteSubAgent"))
	h.wrote("DELETE /agents/claude/sub-agents/code-reviewer?confirm=true&" + inProject + "&scope=project")

	h = open(t, "", stub.Options{})
	h.add("createSubAgent")
	h.into(h.tr("subAgentName"), "docs")
	h.into(h.tr("subAgentDescription"), "Writes docs.")
	h.into(h.tr("subAgentInstruction"), "Write.")
	h.down()
	h.button(h.tr("createSubAgent"))
	h.wrote("POST /agents/claude/sub-agents" + target + ` {"name":"docs","description":"Writes docs.","instruction":"Write."}`)
}

// The address chooses, and a row writes the address.
func TestTheAddressChooses(t *testing.T) {
	h := open(t, "?resource=%E7%99%BC%E7%89%88%E5%89%8D%E6%AA%A2%E6%9F%A5%E5%93%A1&type=sub-agent", stub.Options{})
	h.click("deploy")
	if kind, key := h.Env.Router.Query("type"), h.Env.Router.Query("resource"); kind != "skill" || key != "deploy" {
		t.Errorf("?type=%q ?resource=%q", kind, key)
	}
	h.click(longSkill)
	if key := h.Env.Router.Query("resource"); key != longSkill {
		t.Errorf("?resource=%q", key)
	}
}

// React's edit button does nothing on this page; here it edits.
func TestEditSubAgentOfTheProject(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("code-reviewer")
	h.button(h.tr("editSubAgent"))
	h.into(h.tr("subAgentDescription"), "Reviews twice.")
	h.down()
	h.button(h.tr("save"))
	h.wrote("PUT /agents/claude/sub-agents/code-reviewer" + target + ` {"name":"code-reviewer","description":"Reviews twice.","instruction":"Read the diff and report problems."}`)
}

func TestViewSource(t *testing.T) {
	h := open(t, "", stub.Options{})
	h.click("在來源中檢視")
	want := "/skills?scope=project%3A%2FUsers%2Fdemo%2Fdemo-app&source=acme%2Fproject-skills"
	if got := h.Env.Router.Location(); got != want {
		t.Errorf("at %q, want %q", got, want)
	}
}
