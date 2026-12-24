package skillimport_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func enter(t *testing.T, p pagetest.Page) {
	t.Helper()
	p.Key(0, ui.KeyEnter)
	p.Settle(t)
}

// Enter in a field submits its form, as in a browser.
func TestEnterScans(t *testing.T) {
	p, rec := open(t, stub.Options{}, gitPanel(new(int)), nil)
	click(t, p, "倉庫網址")
	enter(t, p)
	shows(t, p, "請輸入 URL。")
	p.Type(repoURL)
	enter(t, p)
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	scans := rec.sent("POST", "skills/git/scan")
	if len(scans) != 1 {
		t.Fatalf("sent %d scans", len(scans))
	}
	same(t, body(scans[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":null,"branch":null,"session_id":null}`)
}

func TestEnterCreates(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.CreatePanel(e, skillimport.CreateOptions{OnDone: func() { done++ }})
	}, nil)
	fill(t, p, "描述", "寫發版說明")
	fill(t, p, "內容", "# Steps")
	fill(t, p, "技能名稱", "release-notes")
	enter(t, p)
	wait(t, p, "the skill", func() bool { return done == 1 })
	sent := rec.sent("POST", "agents/claude/skills")
	if len(sent) != 1 {
		t.Fatalf("sent %d requests", len(sent))
	}
	same(t, body(sent[0]), `{"name":"release-notes","description":"寫發版說明","author":null,"version":null,"content":"# Steps","tools":null}`)
}

func TestEnterImports(t *testing.T) {
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportFolderPanel(e, skillimport.FolderOptions{Pick: func(bool) (string, error) { return "/Users/demo/skill", nil }})
	}, nil)
	click(t, p, "資料夾")
	wait(t, p, "the path", func() bool { return p.HasText("/Users/demo/skill") })
	press(t, p, ui.RoleTextField, "選擇包含 SKILL.md 的檔案或資料夾")
	enter(t, p)
	wait(t, p, "the import", func() bool { return len(rec.sent("POST", "agents/claude/skills/import")) == 1 })
}

func TestEnterAddsToken(t *testing.T) {
	p, rec := open(t, stub.Options{}, gitPanel(new(int)), nil)
	click(t, p, "私有倉庫？")
	press(t, p, ui.RolePopUpButton, "憑證")
	click(t, p, "新增 Token…")
	fill(t, p, "名稱", "work")
	fill(t, p, "權杖", "ghp_x")
	enter(t, p)
	wait(t, p, "the credential", func() bool { return len(rec.sent("POST", "credentials")) == 1 && !p.HasText("新增憑證") })
	same(t, body(rec.sent("POST", "credentials")[0]), `{"name":"work","token":"ghp_x"}`)
}
