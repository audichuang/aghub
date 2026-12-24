package subagents_test

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/subagents"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

var t9n = i18n.Load("zh-Hant")

type screen struct {
	pagetest.Page
	t   *testing.T
	net *stub.SubagentsNet
}

// open shows the page over a transport that answers as rules say.
func open(t *testing.T, o stub.Options, prepare func(*store.Store) error, rules ...stub.SubagentsRule) screen {
	t.Helper()
	p := pagetest.Open(t, "/sub-agents", subagents.View, o, prepare)
	net := stub.NewSubagentsNet(nil, rules...)
	p.Env.API.HTTP = &http.Client{Transport: net}
	// Lets the held ones go, so that the server can close.
	t.Cleanup(net.Release)
	return screen{p, t, net}
}

// wait advances the window until ok.
func (s screen) wait(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		s.Advance(50 * time.Millisecond)
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.t.Fatalf("waited for %s: %q", what, s.Texts())
}

func (s screen) shows(text string) {
	s.t.Helper()
	s.wait(text, func() bool { return s.HasText(text) })
}

func (s screen) click(name string) {
	s.t.Helper()
	if err := s.Click(name); err != nil {
		s.t.Fatalf("click %q: %v in %q", name, err, s.Texts())
	}
	s.Advance(500 * time.Millisecond)
}

// press clicks the button of name, not a title of the same words.
func (s screen) press(name string) {
	s.t.Helper()
	p, ok := s.button(name)
	if !ok {
		s.t.Fatalf("no button %q: %q", name, s.Texts())
	}
	s.ClickAt(p.Bounds.Center())
	s.Advance(500 * time.Millisecond)
}

// button is the last button of name, the one of the dialog over the page's.
func (s screen) button(name string) (found ui.AccessInfo, ok bool) {
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == name && n.Bounds.W > 0 {
			found, ok = n, true
		}
	}
	return found, ok
}

func (s screen) disabled(name string) bool {
	s.t.Helper()
	b, ok := s.button(name)
	if !ok {
		s.t.Fatalf("no button %q: %q", name, s.Texts())
	}
	return b.Disabled
}

// pick presses the agent of name in a tag group or a list of check boxes.
func (s screen) pick(name string) {
	s.t.Helper()
	var found *ui.AccessInfo
	for _, n := range s.AccessAll() {
		if (n.Role == ui.RoleListItem || n.Role == ui.RoleCheckBox) && n.Name == name && n.Bounds.W > 0 {
			found = &n
		}
	}
	if found == nil {
		s.t.Fatalf("no agent %q: %+v", name, s.AccessAll())
	}
	s.ClickAt(found.Bounds.Center())
	s.Advance(500 * time.Millisecond)
}

// fill types text over what the field of label holds.
func (s screen) fill(label, text string) {
	s.t.Helper()
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleTextField && n.Name == label {
			s.ClickAt(n.Bounds.Center())
			s.Advance(100 * time.Millisecond)
			mod := ui.Ctrl
			if isDarwin {
				mod = ui.Super
			}
			s.Key(mod, ui.KeyA)
			if text == "" {
				s.Key(0, ui.KeyBackspace)
			} else {
				s.Type(text)
			}
			s.Advance(200 * time.Millisecond)
			return
		}
	}
	s.t.Fatalf("no field %q: %+v", label, s.AccessAll())
}

func (s screen) value(label string) string {
	s.t.Helper()
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleTextField && n.Name == label {
			return n.Value
		}
	}
	s.t.Fatalf("no field %q", label)
	return ""
}

// wrote waits for n writes and returns them.
func (s screen) wrote(n int) []string {
	s.t.Helper()
	s.wait("writes", func() bool { return len(s.net.Writes()) >= n })
	return s.net.Writes()
}

func (s screen) same(got []string, want ...string) {
	s.t.Helper()
	if !slices.Equal(got, want) {
		s.t.Errorf("wrote\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// sameRepainted fails when the agent row of name shows other pixels than it
// does painted anew, as when MyGo's layer keeps a stale icon (see mark).
func (s screen) sameRepainted(name string) {
	s.t.Helper()
	s.Advance(time.Second)
	var row ui.Rect
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleCheckBox && n.Name == name {
			row = n.Bounds
		}
	}
	pixels := func() (b []byte) {
		img := s.Image()
		for y := int(row.Y); y < int(row.Y+row.H); y++ {
			o := img.PixOffset(int(row.X), y)
			b = append(b, img.Pix[o:o+int(row.W)*4]...)
		}
		return b
	}
	shown := pixels()
	s.SetScale(2)
	s.SetScale(1)
	s.Advance(100 * time.Millisecond)
	if len(shown) == 0 || !bytes.Equal(pixels(), shown) {
		s.t.Errorf("the row of %s changes as it is painted anew", name)
	}
}

func refuse(method, path, why string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 500, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
}

func answer(method, path, fixture string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 200, Body: stub.SubagentsFixture(fixture)}
}

func hold(method, path string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Hold: true}
}

const longName = "release-notes-writer-for-every-package-in-the-monorepo-including-the-desktop-app"

func TestListAndDetail(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	for _, name := range []string{"code-reviewer", "test-writer", "翻譯助手", longName, "scratch"} {
		if !s.HasText(name) {
			t.Errorf("no %s: %q", name, s.Texts())
		}
	}
	if !s.HasText(t9n.T("noSubAgentsDescription")) {
		t.Errorf("nothing chosen: %q", s.Texts())
	}
	s.click("code-reviewer")
	for _, text := range []string{"Reviews a diff for correctness before it is merged.", "Claude Code", "Codex", t9n.T("addToAgent")} {
		s.shows(text)
	}
	if s.HasText("Report only defects") {
		t.Error("the instruction starts open")
	}
	s.click(t9n.T("subAgentInstruction"))
	s.shows("Report only defects")

	// The search filters by name, and says so when it leaves nothing.
	if err := s.Focus(t9n.T("searchSubAgents")); err != nil {
		t.Fatal(err)
	}
	s.Type("TEST")
	s.wait("the filter", func() bool { _, ok := s.Find("翻譯助手"); return !ok })
	s.Type("zzz")
	s.shows(t9n.T("noResourcesMatch"))
	if s.HasText(t9n.T("noSubAgents")) {
		t.Error("a search claims there are none")
	}
}

func TestEmptyAndLoading(t *testing.T) {
	s := open(t, stub.Options{Empty: true}, nil)
	s.shows(t9n.T("noSubAgents"))
	s = open(t, stub.Options{Delay: time.Hour}, nil)
	for _, text := range []string{t9n.T("noSubAgents"), t9n.T("noSubAgentsDescription")} {
		if s.HasText(text) {
			t.Errorf("loading shows %q", text)
		}
	}
}

func TestErrorAndRetry(t *testing.T) {
	s := open(t, stub.Options{Broken: "agents/all/sub-agents"}, nil)
	s.shows(t9n.T("errorBoundaryTitle"))
	s.click(t9n.T("errorBoundaryDetailsToggle"))
	s.shows("500 Internal Server Error")
	s.Stub.Set(stub.Options{Page: "subagents"})
	s.press(t9n.T("retry"))
	s.shows("test-writer")

	// Reading again fails: the list stays, with the reason over it.
	s.net.Set(refuse("GET", "sub-agents", "disk gone"))
	s.Env.Queries.SubAgentsWritten()
	s.shows("disk gone")
	if !s.HasText("test-writer") {
		t.Errorf("the list went: %q", s.Texts())
	}
	s.net.Set()
	s.press(t9n.T("retry"))
	s.wait("the notice to go", func() bool { return !s.HasText("disk gone") })
}

// form opens the create panel and fills it.
func (s screen) form() {
	s.t.Helper()
	s.click(t9n.T("createSubAgent"))
	s.fill(t9n.T("subAgentName"), " doc-writer ")
	s.fill(t9n.T("subAgentDescription"), "Writes docs.")
	s.fill(t9n.T("subAgentInstruction"), "Write the docs.")
}

const created = `{"name":"doc-writer","description":"Writes docs.","instruction":"Write the docs."}`

func TestCreate(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("POST", "sub-agents"))
	s.click(t9n.T("createSubAgent"))
	s.press(t9n.T("createSubAgent"))
	for _, key := range []string{"validationNameRequired", "validationDescriptionRequired", "validationInstructionRequired"} {
		if !s.HasText(t9n.T(key)) { //keys: validationNameRequired validationDescriptionRequired validationInstructionRequired
			t.Errorf("no %s: %q", key, s.Texts())
		}
	}
	// Claude Code is chosen to begin with; without one the form says so.
	s.pick("Claude Code")
	s.shows(t9n.T("validationAgentsRequired"))
	s.pick("Claude Code")
	if len(s.net.Writes()) != 0 {
		t.Fatalf("sent %q", s.net.Writes())
	}
	s.fill(t9n.T("subAgentName"), " doc-writer ")
	s.wait("the error to clear", func() bool { return !s.HasText(t9n.T("validationNameRequired")) })
	s.fill(t9n.T("subAgentDescription"), "Writes docs.")
	s.fill(t9n.T("subAgentInstruction"), "Write the docs.")
	s.press(t9n.T("createSubAgent"))
	s.shows(t9n.T("creating"))
	if !s.disabled(t9n.T("creating")) {
		t.Error("the button can be pressed again")
	}
	s.same(s.wrote(1), "POST /agents/claude/sub-agents?scope=global "+created)
	s.net.Release()
	s.shows(t9n.T("subAgentCreated"))
}

func TestCreateEnterSubmits(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.form()
	s.fill(t9n.T("subAgentDescription"), "Writes docs.")
	s.Key(0, ui.KeyEnter)
	s.same(s.wrote(1), "POST /agents/claude/sub-agents?scope=global "+created)
}

func TestCreatePartly(t *testing.T) {
	s := open(t, stub.Options{}, nil, refuse("POST", "agents/codex/", "already exists"))
	s.form()
	s.pick("Codex")
	s.press(t9n.T("createSubAgent"))
	s.shows(t9n.T("createError", "error", "Codex: already exists"))
	s.shows(t9n.T("batchCreateSucceededOn", "agents", "Claude Code"))
	if got := s.value(t9n.T("subAgentName")); got != " doc-writer " {
		t.Errorf("the input went: %q", got)
	}
	s.same(s.wrote(2), "POST /agents/claude/sub-agents?scope=global "+created, "POST /agents/codex/sub-agents?scope=global "+created)
	// Again sends the one that failed alone.
	s.net.Set()
	s.press(t9n.T("createSubAgent"))
	s.same(s.wrote(3)[2:], "POST /agents/codex/sub-agents?scope=global "+created)
	s.shows(t9n.T("subAgentCreated"))
}

func TestCreateCancelledThenFails(t *testing.T) {
	s := open(t, stub.Options{}, nil, stub.SubagentsRule{Method: "POST", Path: "sub-agents", Hold: true, Status: 500, Body: `{"error":"no room"}`})
	s.form()
	s.press(t9n.T("createSubAgent"))
	s.press(t9n.T("cancel"))
	s.shows(t9n.T("noSubAgentsDescription"))
	s.wrote(1)
	s.net.Release()
	s.shows(t9n.T("createError", "error", "no room"))
}

const (
	writer = `{"name":"test-writer-2","description":"Writes a failing test first, then the smallest fix.","instruction":"Write the test that fails without the change."}`
	review = `{"name":"code-reviewer","description":"Reviews everything.","instruction":"You are a senior code reviewer.`
)

func TestEdit(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("PUT", "sub-agents"))
	s.click("test-writer")
	s.click(t9n.T("editSubAgent"))
	if got := s.value(t9n.T("subAgentName")); got != "test-writer" {
		t.Errorf("name %q", got)
	}
	s.fill(t9n.T("subAgentName"), "")
	s.press(t9n.T("save"))
	s.shows(t9n.T("validationNameRequired"))
	s.fill(t9n.T("subAgentName"), "test-writer-2")
	s.press(t9n.T("save"))
	s.shows(t9n.T("saving"))
	if !s.disabled(t9n.T("saving")) {
		t.Error("the button can be pressed again")
	}
	got := s.wrote(1)
	s.net.Release()
	s.shows(t9n.T("subAgentUpdated"))
	s.same(got, "PUT /agents/claude/sub-agents/test-writer?scope=global "+writer)
}

func TestEditCancel(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.click("test-writer")
	s.click(t9n.T("editSubAgent"))
	s.press(t9n.T("cancel"))
	s.shows(t9n.T("addToAgent"))
	if len(s.net.Writes()) != 0 {
		t.Errorf("sent %q", s.net.Writes())
	}
}

func TestEditPartly(t *testing.T) {
	s := open(t, stub.Options{}, nil, refuse("PUT", "agents/codex/", "read-only"))
	s.click("code-reviewer")
	s.click(t9n.T("editSubAgent"))
	s.fill(t9n.T("subAgentDescription"), "Reviews everything.")
	s.press(t9n.T("save"))
	s.shows(t9n.T("updateSubAgentError"))
	s.shows("Codex: read-only")
	if got := s.value(t9n.T("subAgentDescription")); got != "Reviews everything." {
		t.Errorf("the input went: %q", got)
	}
	got := s.wrote(2)
	if len(got) < 2 || !strings.HasPrefix(got[0], "PUT /agents/claude/sub-agents/code-reviewer?scope=global "+review) ||
		!strings.HasPrefix(got[1], "PUT /agents/codex/sub-agents/code-reviewer?scope=global "+review) {
		t.Errorf("wrote %q", got)
	}
}

func TestDelete(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("DELETE", "sub-agents"))
	s.click("code-reviewer")
	s.click(t9n.T("deleteSubAgent"))
	s.shows(t9n.T("deleteSubAgentConfirm", "name", "code-reviewer"))
	s.press(t9n.T("cancel"))
	s.wait("the dialog to close", func() bool { return !s.HasText(t9n.T("deleteSubAgentConfirm", "name", "code-reviewer")) })
	s.click(t9n.T("deleteSubAgent"))
	s.press(t9n.T("deleteSubAgent"))
	got := s.wrote(2)
	if !s.disabled(t9n.T("cancel")) || !s.HasText(t9n.T("deleteSubAgentConfirm", "name", "code-reviewer")) {
		t.Errorf("pending: %q", s.Texts())
	}
	s.net.Release()
	s.shows(t9n.T("subAgentDeleted"))
	s.shows(t9n.T("noSubAgentsDescription"))
	s.same(got,
		"DELETE /agents/claude/sub-agents/code-reviewer?confirm=true&scope=global",
		"DELETE /agents/codex/sub-agents/code-reviewer?confirm=true&scope=global")
}

func TestDeletePartly(t *testing.T) {
	s := open(t, stub.Options{}, nil, refuse("DELETE", "agents/codex/", "permission denied"))
	s.click("code-reviewer")
	s.click(t9n.T("deleteSubAgent"))
	s.press(t9n.T("deleteSubAgent"))
	s.shows(t9n.T("bulkDeleteFailedItems", "count", 1, "items", "code-reviewer (codex): permission denied"))
	s.wait("the dialog to close", func() bool { return !s.HasText(t9n.T("deleteSubAgentConfirm", "name", "code-reviewer")) })
	s.shows(t9n.T("addToAgent"))
}

const source = `{"source":{"agent":"claude","scope":"global","project_root":null,"name":"code-reviewer"},`

func TestManageAgents(t *testing.T) {
	s := open(t, stub.Options{}, nil, hold("POST", "reconcile"))
	s.click("test-writer")
	s.press(t9n.T("addToAgent"))
	s.shows(t9n.T("alreadyAdded"))
	s.shows(t9n.T("unconfigured"))
	if !s.disabled(t9n.T("applyChanges")) {
		t.Error("nothing to apply")
	}
	s.pick("Codex")
	s.shows("+ " + t9n.T("adding"))
	s.pick("Claude Code")
	s.shows("− " + t9n.T("removing"))
	s.press(t9n.T("applyChanges"))
	s.shows(t9n.T("applying"))
	if !s.disabled(t9n.T("cancel")) || !s.disabled(t9n.T("applying")) {
		t.Error("pending, both can be pressed")
	}
	s.same(s.wrote(1), "POST /sub-agents/reconcile "+
		`{"source":{"agent":"claude","scope":"global","project_root":null,"name":"test-writer"},"added":["codex"],"removed":["claude"],"confirm":true}`)
	s.net.Release()
	s.shows(t9n.T("agentChangesApplied", "count", 1))
	s.wait("the dialog to close", func() bool { return !s.HasText(t9n.T("applyChanges")) })
}

func TestManagePartlyAndRefused(t *testing.T) {
	s := open(t, stub.Options{}, nil, answer("POST", "reconcile", "reconcile.partial"))
	s.click("code-reviewer")
	s.press(t9n.T("addToAgent"))
	s.pick("Claude Code")
	s.press(t9n.T("applyChanges"))
	s.shows(t9n.T("agentChangesFailed", "success", 1, "failed", 1))
	s.shows("Permission denied (os error 13)")
	if _, ok := s.button(t9n.T("applyChanges")); !ok {
		t.Fatal("the dialog closed")
	}
	s.same(s.wrote(1), "POST /sub-agents/reconcile "+source+`"added":null,"removed":["claude"],"confirm":true}`)

	s.net.Set(refuse("POST", "reconcile", "server went away"))
	s.press(t9n.T("applyChanges"))
	s.shows("server went away")
	s.wait("no spinner", func() bool { _, ok := s.button(t9n.T("applyChanges")); return ok })
	// Closing and opening starts over.
	s.press(t9n.T("cancel"))
	s.press(t9n.T("addToAgent"))
	if s.HasText("Permission denied (os error 13)") {
		t.Errorf("the last outcome stays: %q", s.Texts())
	}
}

func projects(p *store.Store) error {
	_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
	return err
}

const destination = `"destinations":[{"agent":"codex","scope":"project","project_root":"/Users/demo/demo-app"}]}`

func TestTransferNowhere(t *testing.T) {
	s := open(t, stub.Options{}, nil)
	s.click("code-reviewer")
	s.press(t9n.T("transfer"))
	s.shows(t9n.T("noTransferDestinations"))
	if !s.disabled(t9n.T("transfer")) {
		t.Error("nothing to copy to")
	}
}

// choose opens the dialog of code-reviewer and picks the project.
func (s screen) choose() {
	s.t.Helper()
	s.click("code-reviewer")
	s.press(t9n.T("transfer"))
	s.shows(t9n.T("transferDescription", "name", "code-reviewer"))
	s.click(t9n.T("selectScopePlaceholder"))
	s.click("demo-app")
}

func TestTransfer(t *testing.T) {
	s := open(t, stub.Options{}, projects, answer("GET", "scope=project", "list.project"), hold("POST", "transfer"))
	s.choose()
	s.shows(t9n.T("selectAgentsForCopy", "destination", "demo-app"))
	// Claude Code has it there already.
	s.shows(t9n.T("alreadyAdded"))
	if !s.disabled(t9n.T("transfer")) {
		t.Error("nothing is chosen")
	}
	s.pick("Codex")
	s.shows("+ " + t9n.T("adding"))
	s.press(t9n.T("transfer"))
	s.shows(t9n.T("copyingToTargets", "count", 1))
	s.same(s.wrote(1), "POST /sub-agents/transfer "+source+destination)
	s.net.Release()
	s.shows(t9n.T("transferApplied", "count", 1))
	s.wait("the dialog to close", func() bool { return !s.HasText(t9n.T("transferDescription", "name", "code-reviewer")) })
}

func TestTransferPartlyAndRefused(t *testing.T) {
	s := open(t, stub.Options{}, projects, answer("GET", "scope=project", "list.project"), answer("POST", "transfer", "transfer.partial"))
	s.choose()
	s.pick("Codex")
	s.press(t9n.T("transfer"))
	s.shows(t9n.T("agentChangesFailed", "success", 1, "failed", 1))
	s.shows("Permission denied (os error 13)")
	s.sameRepainted("Claude Code")

	s.net.Set(answer("GET", "scope=project", "list.project"), refuse("POST", "transfer", "server went away"))
	s.wait("the destination read again", func() bool { b, ok := s.button(t9n.T("transfer")); return ok && !b.Disabled })
	s.press(t9n.T("transfer"))
	s.shows("server went away")
}

// A copy refused as a whole ends the row's spinner with the reason, and can be
// tried again.
func TestTransferRefused(t *testing.T) {
	s := open(t, stub.Options{}, projects, answer("GET", "scope=project", "list.project"), refuse("POST", "transfer", "server went away"))
	s.choose()
	s.pick("Codex")
	s.press(t9n.T("transfer"))
	s.wait("the reason in the row and the toast", func() bool {
		n := 0
		for _, text := range s.Texts() {
			if text == "server went away" {
				n++
			}
		}
		return n == 2
	})
	s.wait("the button back", func() bool { b, ok := s.button(t9n.T("transfer")); return ok && !b.Disabled })
	s.net.Set(answer("GET", "scope=project", "list.project"))
	s.press(t9n.T("transfer"))
	s.shows(t9n.T("transferApplied", "count", 1))
	s.same(s.wrote(2), "POST /sub-agents/transfer "+source+destination, "POST /sub-agents/transfer "+source+destination)
}

func TestTransferDestinationUnread(t *testing.T) {
	s := open(t, stub.Options{}, projects, refuse("GET", "scope=project", "not a directory"))
	s.choose()
	s.shows("not a directory")
	if !s.disabled(t9n.T("transfer")) {
		t.Error("copying blind")
	}
	s.net.Set(answer("GET", "scope=project", "list.project"))
	s.press(t9n.T("retry"))
	s.shows(t9n.T("alreadyAdded"))
}

func TestNoAgents(t *testing.T) {
	s := open(t, stub.Options{}, nil, stub.SubagentsRule{Method: "GET", Path: "agents/availability", Status: 200, Body: "[]"})
	s.Env.RetryAgents()
	// With no agent in use there is nothing to list, and nowhere to create.
	s.shows(t9n.T("noSubAgents"))
	s.click(t9n.T("createSubAgent"))
	s.shows(t9n.T("noAgentsAvailable"))
	s.shows(t9n.T("noAgentsAvailableHelp"))
	if !s.disabled(t9n.T("createSubAgent")) {
		t.Error("creating for nobody")
	}
}
