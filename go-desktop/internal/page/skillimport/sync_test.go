package skillimport_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func installed(agent, path string) api.SkillResponse {
	source := api.ConfigSource("global")
	return api.SkillResponse{Name: "pdf-tools", Agent: &agent, Source: &source, SourcePath: &path}
}

func syncDialog(shown **ui.Signal[bool]) func(*page.Env) {
	return func(e *page.Env) {
		open := ui.NewSignal(true)
		*shown = open
		skillimport.SyncDialog(e, open, skillimport.SyncOptions{
			Items: []api.SkillResponse{
				installed("claude", "/Users/demo/.claude/skills/pdf-tools/SKILL.md"),
				installed("codex", "/Users/demo/.codex/skills/pdf-tools/SKILL.md"),
			},
			SourceURL: repoURL, SkillPath: "skills/pdf-tools/SKILL.md",
		})
	}
}

func TestSyncDialog(t *testing.T) {
	var shown *ui.Signal[bool]
	refuse := true
	p, rec := open(t, stub.Options{}, syncDialog(&shown), func(c call) (int, string, bool) {
		return 500, `{"error":"copy failed","code":"INTERNAL"}`, c.path == "skills/git/sync" && refuse
	})

	click(t, p, "掃描")
	wait(t, p, "the match", func() bool { return p.HasText("anthropic") })
	same(t, body(rec.sent("POST", "skills/git/scan")[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":null,"branch":null,"session_id":null}`)

	click(t, p, "確認")
	wait(t, p, "the refusal", func() bool { return p.HasText("copy failed") })
	refuse = false
	click(t, p, "確認")
	wait(t, p, "the sync", func() bool { return !shown.Peek() })
	same(t, body(rec.sent("POST", "skills/git/sync")[1]), `{"session_id":"session-1","name":"pdf-tools","scope":"global","project_root":null,"skill_path":"skills/pdf-tools","source_paths":["/Users/demo/.claude/skills/pdf-tools/SKILL.md","/Users/demo/.codex/skills/pdf-tools/SKILL.md"]}`)
}

func TestSyncDialogNoMatch(t *testing.T) {
	var shown *ui.Signal[bool]
	p, rec := open(t, stub.Options{Empty: true}, syncDialog(&shown), nil)
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("在此分支的儲存庫中未找到此 Skill。") })
	click(t, p, "確認")
	if n := len(rec.sent("POST", "skills/git/sync")); n != 0 {
		t.Errorf("synced %d times without a match", n)
	}
}

func TestInstallModal(t *testing.T) {
	confirmed := 0
	results := ui.NewSignalFunc([]logic.InstallResult(nil), func(a, b []logic.InstallResult) bool { return false })
	p, _ := open(t, stub.Options{}, func(e *page.Env) {
		open, toProject, project := ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal("")
		skillimport.InstallModal(e, open, skillimport.InstallModalOptions{
			Name: "pdf-tools", Source: "github/acme/agent-skills", ToProject: toProject, Project: project,
			Results: results,
			OnConfirm: func() {
				confirmed++
				results.Set([]logic.InstallResult{
					{AgentID: "claude", DisplayName: "Claude Code", Status: "success"},
					{AgentID: "codex", DisplayName: "Codex", Status: "error", Error: "already exists"},
				})
			},
		})
	}, nil)

	shows(t, p, "安裝技能", "pdf-tools", "github/acme/agent-skills", "安裝到專案")
	click(t, p, "安裝")
	if confirmed != 1 {
		t.Fatalf("confirmed %d times", confirmed)
	}
	shows(t, p, "Claude Code", "安裝成功", "Codex", "already exists", "完成")
	hides(t, p, "安裝到專案")
}
