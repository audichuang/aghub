package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

var zh = i18n.Load("zh-Hant")

// actions is the skills page over the stub, with a transport that keeps what
// was written and can hold or refuse a request.
type actions struct {
	*Model
	*ui.Tester
	net *stub.SubagentsNet
	t   *testing.T
}

// tokensGoAlong checks that every request which reads a source carries the
// token of that source, which here is the source itself.
type tokensGoAlong struct {
	http.RoundTripper
	t *testing.T
}

func (n tokensGoAlong) RoundTrip(r *http.Request) (*http.Response, error) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/skills/")
	switch path {
	case "git/scan", "sources/diff", "apply-update", "apply-updates", "accept-rename", "check-updates":
		if got := r.Header.Get(api.ForwardTokensHeader); !strings.Contains(got, "https://github.com/") {
			n.t.Errorf("%s %s went with the token of %q", r.Method, path, got)
		}
	}
	return n.RoundTripper.RoundTrip(r)
}

func openActions(t *testing.T, prepare func(*Model), rules ...stub.SubagentsRule) actions {
	t.Helper()
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	net := stub.NewSubagentsNet(nil, rules...)
	client := api.New(server.URL + "/api/v1")
	client.HTTP.Transport = tokensGoAlong{net, t}
	client.GitTokens = func(sources []string) (string, error) { return strings.Join(sources, " "), nil }
	m := New(client, zh, "", tempStore(t))
	if prepare != nil {
		prepare(m)
	}
	m.Navigate("/skills")
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
	a := actions{m, tt, net, t}
	a.settle()
	return a
}

func (a actions) settle() {
	a.t.Helper()
	a.Advance(time.Second)
	if err := a.Settle(a.Tester, nil); err != nil {
		a.t.Fatal(err)
	}
	a.Advance(time.Second)
}

func (a actions) press(label string) {
	a.t.Helper()
	if err := a.Click(label); err != nil {
		a.t.Fatal(err)
	}
	a.settle()
}

// button presses the last button named label: the one of the dialog on top,
// where the page or the dialog's title has the same words.
func (a actions) button(label string) {
	a.t.Helper()
	var at *ui.Rect
	for _, n := range a.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == label && !n.Disabled {
			at = &n.Bounds
		}
	}
	if at == nil {
		a.t.Fatalf("no button %q; shown %q", label, a.Texts())
	}
	a.ClickAt(at.Center())
	a.settle()
}

// until waits for what arrives after a request the page does not show as busy.
func (a actions) until(what string, ok func() bool) {
	a.t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); a.Advance(100 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatalf("no %s; shown %q", what, a.Texts())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (a actions) sees(texts ...string) {
	a.t.Helper()
	for _, text := range texts {
		a.until(text, func() bool { return a.HasText(text) })
	}
}

// wrote waits for one write holding every part.
// writes are the requests that change something: the layout preview is a POST
// that does not.
func (a actions) writes() []string {
	return slices.DeleteFunc(a.net.Writes(), func(w string) bool { return strings.Contains(w, `"dry_run":true`) })
}

func (a actions) wrote(parts ...string) {
	a.t.Helper()
	a.until("write of "+strings.Join(parts, " "), func() bool {
		return slices.ContainsFunc(a.writes(), func(w string) bool {
			return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(w, p) })
		})
	})
}

func TestDeleteSkill(t *testing.T) {
	a := openActions(t, nil)
	warning := zh.T("deleteSkillWarning", "count", 2)
	a.press(zh.T("deleteSkill"))
	a.sees(warning, "/Users/demo/.codex/skills/pdf/SKILL.md")
	a.press(zh.T("deleteAll"))
	a.wrote("DELETE /skills/by-name", `"name":"pdf"`, `"agents":["claude","codex"]`, `"confirm":true`)
	a.until("closed dialog", func() bool { return !a.HasText(warning) })
}

func TestDeleteSkillRefused(t *testing.T) {
	a := openActions(t, nil, stub.SubagentsRule{Method: "DELETE", Path: "skills/by-name", Status: 400, Body: `{"error":"boom","code":"INTERNAL"}`})
	a.press(zh.T("deleteSkill"))
	a.press(zh.T("deleteAll"))
	a.sees("boom", zh.T("deleteSkillWarning", "count", 2))
}

func TestDeleteSkillPending(t *testing.T) {
	a := openActions(t, nil, stub.SubagentsRule{Method: "DELETE", Path: "skills/by-name", Hold: true})
	a.press(zh.T("deleteSkill"))
	if err := a.Click(zh.T("deleteAll")); err != nil {
		t.Fatal(err)
	}
	a.sees(zh.T("deleting"))
	// Released before it is sent, the request would be held for good.
	a.wrote("DELETE /skills/by-name")
	_ = a.Click(zh.T("deleteAll"))
	a.Advance(time.Second)
	a.net.Release()
	a.until("closed dialog", func() bool { return !a.HasText(zh.T("deleting")) })
	if w := a.writes(); len(w) != 1 {
		t.Errorf("a second press while deleting wrote %q", w)
	}
}

func TestDeleteSkillHoldersFail(t *testing.T) {
	a := openActions(t, nil, stub.SubagentsRule{Method: "GET", Path: "/holders", Status: 400, Body: `{"error":"no holders","code":"INTERNAL"}`})
	a.press(zh.T("deleteSkill"))
	a.sees("no holders", zh.T("retry"))
	_ = a.Click(zh.T("deleteAll"))
	a.Advance(time.Second)
	if w := a.writes(); len(w) != 0 {
		t.Errorf("deleted without knowing the holders: %q", w)
	}
	a.net.Set()
	a.press(zh.T("retry"))
	a.sees(zh.T("deleteSkillWarning", "count", 2))
}

func TestDeleteLocation(t *testing.T) {
	a := openActions(t, nil)
	a.press(zh.T("delete"))
	a.sees(zh.T("deleteSkillForAgentTitle", "agent", "Claude Code"), "/Users/demo/.claude/skills/pdf")
	a.press(zh.T("delete"))
	a.wrote("DELETE /skills/by-path", `"source_path":"/Users/demo/.claude/skills/pdf/SKILL.md"`, `"agents":["claude"]`, `"scope":"global"`)
}

func TestSkillTags(t *testing.T) {
	a := openActions(t, nil)
	a.press(zh.T("manageTags"))
	a.sees(zh.T("editTagsFor", "name", "pdf"), zh.T("noTagsYet"))
	if err := a.Focus(zh.T("addTag")); err != nil {
		t.Fatal(err)
	}
	a.Type("  常用 ")
	a.Key(0, ui.KeyEnter)
	a.settle()
	tags, err := a.env.Store.SkillTags()
	if err != nil || !slices.Equal(tags["pdf"], []string{"常用"}) {
		t.Fatalf("saved %v, %v", tags, err)
	}
	a.press(zh.T("removeTag", "tag", "常用"))
	a.sees(zh.T("noTagsYet"))
	if tags, _ := a.env.Store.SkillTags(); len(tags["pdf"]) != 0 {
		t.Errorf("kept %v", tags)
	}
}

func TestManageSkillAgents(t *testing.T) {
	a := openActions(t, nil)
	a.press(zh.T("manageAgents"))
	a.press("Codex")
	a.sees("− " + zh.T("removing"))
	a.press(zh.T("applyChanges"))
	a.sees(zh.T("bulkAgentsConfirmRemoveTitle"), zh.T("manageAgentsConfirmRemoveBody", "count", 1))
	if w := a.writes(); len(w) != 0 {
		t.Fatalf("removed before the confirmation: %q", w)
	}
	a.press(zh.T("applyChanges"))
	a.wrote("POST /skills/reconcile", `"agent":"claude"`, `"added":null`, `"removed":["codex"]`, `"confirm":true`, `"name":"pdf"`)
	a.sees(zh.T("agentChangesApplied", "count", 1))
}

func TestTransferSkill(t *testing.T) {
	a := openActions(t, func(m *Model) {
		if _, err := m.env.Store.AddProject(m.env.Connection, "示範專案", "/Users/demo/project"); err != nil {
			t.Fatal(err)
		}
		// The recordings answer every scope alike; the project has nothing.
	}, stub.SubagentsRule{Method: "GET", Path: "project_root=%2FUsers%2Fdemo%2Fproject", Status: 200, Body: "[]"})
	a.press(zh.T("transfer"))
	a.press(zh.T("selectScopePlaceholder"))
	a.press("示範專案")
	a.sees(zh.T("selectAgentsForCopy", "destination", "示範專案"))
	a.press("Codex")
	a.button(zh.T("transfer"))
	a.wrote("POST /skills/transfer", `"agent":"codex","scope":"project","project_root":"/Users/demo/project"`)
}
