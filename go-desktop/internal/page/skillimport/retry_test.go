package skillimport_test

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// What could not be read says why and can be asked for again.
func TestRetries(t *testing.T) {
	var shown *ui.Signal[bool]
	for name, c := range map[string]struct {
		view  func(*page.Env)
		path  string
		reach func(pagetest.Page)
		after string // shown once it is read
	}{
		"agents": {func(e *page.Env) { skillimport.CreatePanel(e, skillimport.CreateOptions{}) }, "agents", func(pagetest.Page) {}, "Gemini CLI"},
		"coverage": {gitPanel(new(int)), "skills/coverage", func(p pagetest.Page) {
			fill(t, p, "倉庫網址", repoURL)
			click(t, p, "掃描")
			wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
		}, "Gemini CLI + OpenCode"},
		"credentials": {syncDialog(&shown), "credentials", func(p pagetest.Page) { click(t, p, "私有倉庫？") }, "憑證"},
	} {
		t.Run(name, func(t *testing.T) {
			var fail atomic.Bool
			fail.Store(true)
			p, _ := open(t, stub.Options{}, c.view, func(r call) (int, string, bool) {
				return 500, `{"error":"store is locked","code":"INTERNAL"}`, r.path == c.path && fail.Load()
			})
			c.reach(p)
			wait(t, p, "the reason", func() bool { return p.HasText("store is locked") })
			if count(p.Texts(), c.after) != 0 {
				t.Errorf("%q shown without being read: %q", c.after, p.Texts())
			}
			fail.Store(false)
			click(t, p, "重試")
			wait(t, p, "the answer", func() bool { return count(p.Texts(), c.after) > 0 && !p.HasText("store is locked") })
		})
	}
}

// The titles of the three steps fold and unfold them.
func TestGitImportSteps(t *testing.T) {
	p, _ := open(t, stub.Options{}, gitPanel(new(int)), nil)
	fill(t, p, "倉庫網址", repoURL)
	// A step not reached does not open.
	press(t, p, ui.RoleButton, "選擇要安裝的 skills")
	shows(t, p, "掃描")
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	press(t, p, ui.RoleButton, "選擇要安裝的 skills")
	hides(t, p, "release-checklist")
	shows(t, p, "5 skills 已選取")
	press(t, p, ui.RoleButton, "選擇要安裝的 skills")
	shows(t, p, "release-checklist")

	click(t, p, "安裝已選")
	wait(t, p, "the results", func() bool { return p.HasText("再次匯入") })
	press(t, p, ui.RoleButton, "安裝完成")
	hides(t, p, "再次匯入")
	press(t, p, ui.RoleButton, "安裝完成")
	shows(t, p, "再次匯入")
}

// The whole card of a skill checks it, not its box alone.
func TestGitImportCardClick(t *testing.T) {
	p, rec := open(t, stub.Options{}, gitPanel(new(int)), nil)
	fill(t, p, "倉庫網址", repoURL)
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	click(t, p, "取消全選", "Fill PDF forms from a JSON file.", "安裝已選")
	wait(t, p, "the install", func() bool { return len(rec.sent("POST", "skills/git/install")) == 1 })
	same(t, body(rec.sent("POST", "skills/git/install")[0]), `{"session_id":"session-1","skill_paths":["skills/pdf-tools-extra"],"agents":["claude","codex","gemini","opencode","pi","acme-internal"],"scope":"global","project_root":null}`)
}

func TestSyncDialogNewToken(t *testing.T) {
	var shown *ui.Signal[bool]
	p, rec := open(t, stub.Options{}, syncDialog(&shown), nil)
	click(t, p, "私有倉庫？")
	press(t, p, ui.RolePopUpButton, "憑證")
	click(t, p, "新增 Token…")
	fill(t, p, "名稱", "work")
	fill(t, p, "權杖", "ghp_x")
	click(t, p, "建立")
	wait(t, p, "the credential", func() bool { return len(rec.sent("POST", "credentials")) == 1 && !p.HasText("新增憑證") })
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return len(rec.sent("POST", "skills/git/scan")) == 1 })
	// The new credential is the one picked.
	same(t, body(rec.sent("POST", "skills/git/scan")[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":"cred-new","branch":null,"session_id":null}`)
}
