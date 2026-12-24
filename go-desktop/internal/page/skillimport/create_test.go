package skillimport_test

import (
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestCreatePanel(t *testing.T) {
	done, refuse := 0, true
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.CreatePanel(e, skillimport.CreateOptions{OnDone: func() { done++ }})
	}, func(c call) (int, string, bool) {
		return 409, `{"error":"a skill of that name exists","code":"RESOURCE_EXISTS"}`, refuse && c.path == "agents/codex/skills"
	})

	click(t, p, "建立")
	shows(t, p, "請輸入技能名稱。", "請輸入技能描述。")
	if n := len(rec.sent("POST", "agents/claude/skills")); n != 0 {
		t.Fatalf("an empty form sent %d requests", n)
	}

	fill(t, p, "技能名稱", "  release-notes  ")
	fill(t, p, "描述", "寫發版說明")
	fill(t, p, "內容", "# Steps")
	fill(t, p, "相依工具", "Read, ,Bash ")
	click(t, p, "Codex", "建立")
	wait(t, p, "both answers", func() bool { return p.HasText("a skill of that name exists") })

	first := rec.sent("POST", "agents/claude/skills")
	if len(first) != 1 || first[0].query != "scope=global" {
		t.Fatalf("claude got %+v", first)
	}
	same(t, body(first[0]), `{"name":"release-notes","description":"寫發版說明","author":null,"version":null,"content":"# Steps","tools":["Read","Bash"]}`)
	shows(t, p, "Codex: a skill of that name exists")
	if done != 0 {
		t.Fatal("a partial failure left the panel")
	}

	// Trying again repeats only the agent that failed.
	refuse = false
	click(t, p, "建立")
	wait(t, p, "the retry", func() bool { return done == 1 })
	if a, b := len(rec.sent("POST", "agents/claude/skills")), len(rec.sent("POST", "agents/codex/skills")); a != 1 || b != 2 {
		t.Errorf("claude got %d requests and codex %d, want 1 and 2", a, b)
	}
}

func TestImportFolderPanel(t *testing.T) {
	done := 0
	var chosen string
	var fail error
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportFolderPanel(e, skillimport.FolderOptions{
			ProjectPath: "/Users/demo/app", OnDone: func() { done++ },
			Pick: func(bool) (string, error) { return chosen, fail },
		})
	}, nil)

	click(t, p, "匯入")
	shows(t, p, "請先選擇檔案或資料夾。")

	fail = errString("no dialog service")
	click(t, p, "資料夾")
	wait(t, p, "the picker's error", func() bool { return p.HasText("no dialog service") })

	chosen, fail = "/Users/demo/下載/我的技能.skill", nil
	click(t, p, "檔案")
	wait(t, p, "the path", func() bool { return p.HasText(chosen) })
	click(t, p, "匯入")
	wait(t, p, "the import", func() bool { return done == 1 })
	sent := rec.sent("POST", "agents/claude/skills/import")
	if len(sent) != 1 || sent[0].query != "project_root=%2FUsers%2Fdemo%2Fapp&scope=project" {
		t.Fatalf("sent %+v", sent)
	}
	same(t, body(sent[0]), `{"path":"/Users/demo/下載/我的技能.skill"}`)
}

type errString string

func (e errString) Error() string { return string(e) }
