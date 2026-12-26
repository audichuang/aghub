package skillimport_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The ways out of each panel, and what they must not send.
func TestPanelCancel(t *testing.T) {
	left := 0
	leave := func() { left++ }
	for name, view := range map[string]func(*page.Env){
		"create": func(e *page.Env) { skillimport.CreatePanel(e, skillimport.CreateOptions{OnDone: leave}) },
		"folder": func(e *page.Env) {
			skillimport.ImportFolderPanel(e, skillimport.FolderOptions{OnDone: leave, Pick: func(bool) (string, error) { return "", nil }})
		},
		"git": gitPanel(&left),
	} {
		t.Run(name, func(t *testing.T) {
			before := left
			p, rec := open(t, stub.Options{}, view, nil)
			if name == "folder" {
				// A cancelled picker changes nothing.
				click(t, p, "檔案", "匯入")
				shows(t, p, "請先選擇檔案或資料夾。")
			}
			click(t, p, "取消")
			if left != before+1 {
				t.Error("cancel did not leave")
			}
			if n := len(rec.sent("POST", "agents/claude/skills/import")) + len(rec.sent("POST", "skills/git/scan")); n != 0 {
				t.Errorf("sent %d requests", n)
			}
		})
	}
}

func TestGitImportButtons(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL, OnDone: func() { done++ }})
	}, nil)
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })

	click(t, p, "返回")
	hides(t, p, "release-checklist", "安裝已選")
	click(t, p, "掃描")
	wait(t, p, "the scan again", func() bool { return p.HasText("release-checklist") })

	// The preview shows where the skill is in the repository, and closes.
	press(t, p, ui.RoleButton, "描述")
	if count(p.Texts(), "skills/pdf-tools") == 0 {
		t.Errorf("no preview: %q", p.Texts())
	}
	click(t, p, "取消")
	if count(p.Texts(), "skills/pdf-tools") != 0 {
		t.Errorf("the preview stayed: %q", p.Texts())
	}

	click(t, p, "取消全選", "全選", "安裝已選")
	wait(t, p, "the results", func() bool { return p.HasText("再次匯入") })
	// The card's accessible name follows its heading.
	if !slices.ContainsFunc(p.AccessAll(), func(a ui.AccessInfo) bool { return a.Role == ui.RoleButton && a.Name == "安裝完成" }) {
		t.Error("the last card is not named by what it reads")
	}
	same(t, body(rec.sent("POST", "skills/git/install")[0]), `{"session_id":"session-1","skill_paths":["skills/pdf-tools","skills/release-checklist","skills/繁體中文技術寫作指引","skills/long","skills/pdf-tools-extra"],"agents":["claude","codex","gemini","opencode","pi","acme-internal"],"scope":"global","project_root":null}`)
	click(t, p, "完成")
	if done != 1 {
		t.Error("done did not leave")
	}
}

func TestSyncDialogButtons(t *testing.T) {
	var shown *ui.Signal[bool]
	p, rec := open(t, stub.Options{}, syncDialog(&shown), nil)

	// A private repository cannot be scanned before a credential is chosen.
	click(t, p, "私有倉庫？", "掃描")
	if n := len(rec.sent("POST", "skills/git/scan")); n != 0 {
		t.Fatalf("scanned %d times without a credential", n)
	}
	press(t, p, ui.RolePopUpButton, "憑證")
	click(t, p, "github.com", "掃描")
	wait(t, p, "the match", func() bool { return p.HasText("anthropic") })
	same(t, body(rec.sent("POST", "skills/git/scan")[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":"c1","branch":null,"session_id":null}`)

	press(t, p, ui.RoleButton, "pdf-tools")
	if count(p.Texts(), "skills/pdf-tools") == 0 {
		t.Errorf("no preview: %q", p.Texts())
	}
	click(t, p, "取消")
	if count(p.Texts(), "skills/pdf-tools") != 0 || !shown.Peek() {
		t.Errorf("want the preview gone and the dialog kept: %q", p.Texts())
	}

	press(t, p, ui.RolePopUpButton, "分支")
	click(t, p, "next")
	wait(t, p, "the branch", func() bool { return len(rec.sent("POST", "skills/git/scan")) == 2 })
	same(t, body(rec.sent("POST", "skills/git/scan")[1]), `{"url":"https://github.com/acme/agent-skills","credential_id":"c1","branch":"next","session_id":"session-1"}`)

	click(t, p, "取消")
	if shown.Peek() {
		t.Error("cancel kept the dialog")
	}
	if n := len(rec.sent("POST", "skills/git/sync")); n != 0 {
		t.Errorf("synced %d times", n)
	}
}

func TestTokenLink(t *testing.T) {
	p, _ := open(t, stub.Options{}, func(e *page.Env) { skillimport.ImportGitPanel(e, skillimport.GitOptions{}) }, nil)
	click(t, p, "私有倉庫？")
	press(t, p, ui.RolePopUpButton, "憑證")
	click(t, p, "新增 Token…", "在 GitHub 生成 →")
	if urls := p.OpenedURLs(); len(urls) != 1 || urls[0] != "https://github.com/settings/tokens/new?scopes=repo,read:org&description=aghub" {
		t.Errorf("opened %q", urls)
	}
}

func TestInstallModalProject(t *testing.T) {
	open, toProject, project := ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal("")
	results := ui.NewSignalFunc([]logic.InstallResult(nil), func(_, _ []logic.InstallResult) bool { return false })
	var id string
	p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) {
		skillimport.InstallModal(e, open, skillimport.InstallModalOptions{
			Name: "pdf-tools", Source: "github/acme/agent-skills", ToProject: toProject, Project: project,
			Results: results,
			OnConfirm: func() {
				results.Set([]logic.InstallResult{{AgentID: "claude", DisplayName: "Claude Code", Status: "success"}})
			},
		})
	}, stub.Options{}, func(s *store.Store) error {
		added, err := s.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
		id = added.ID
		return err
	})

	click(t, p, "安裝到專案")
	press(t, p, ui.RolePopUpButton, "選擇專案")
	click(t, p, "demo-app")
	if !toProject.Peek() || project.Peek() != id {
		t.Errorf("chose %v %q, want the project %q", toProject.Peek(), project.Peek(), id)
	}
	click(t, p, "取消")
	if open.Peek() {
		t.Error("cancel kept the dialog")
	}

	open.Set(true)
	p.Settle(t)
	click(t, p, "安裝", "完成")
	if open.Peek() {
		t.Error("done kept the dialog")
	}
}
