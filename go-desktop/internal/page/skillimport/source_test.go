package skillimport_test

import (
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

var acme = skillimport.SourceRow{
	Source: "acme/agent-skills", SourceURL: repoURL, SourceType: "github", IsPrivate: true, Scope: "global",
}

func detail(imported *int) func(*page.Env) {
	return func(e *page.Env) {
		skillimport.SourceDetail(e, skillimport.SourceOptions{Row: acme, OnImport: func() { *imported++ }})
	}
}

func TestSourceDetail(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("pdf-tools") })

	shows(t, p, "acme/agent-skills", repoURL, "old-notes", "no longer in the source", "private-notes")
	// What is up to date stays folded.
	hides(t, p, "a-very-long-skill-name-that-keeps-going")
	diff := rec.sent("GET", "skills/sources/diff")
	if len(diff) != 1 || diff[0].query != "scope=global&source=https%3A%2F%2Fgithub.com%2Facme%2Fagent-skills" {
		t.Errorf("diff asked as %+v", diff)
	}
	// The preview of orphaned locks only looks.
	same(t, body(rec.sent("POST", "skills/prune-lock")[0]), `{"scope":"global","projectRoot":null,"confirm":false}`)

	click(t, p, "從此來源匯入")
	if imported != 1 {
		t.Error("the import button did nothing")
	}
	click(t, p, "在 GitHub 查看 pdf-tools（開啟瀏覽器）")
	if urls := p.OpenedURLs(); len(urls) != 1 || urls[0] != repoURL+"/blob/main/skills/pdf-tools/SKILL.md" {
		t.Errorf("opened %q", urls)
	}

	click(t, p, "更新")
	wait(t, p, "the update", func() bool { return len(rec.sent("GET", "skills/sources/diff")) > 1 })
	same(t, body(rec.sent("POST", "skills/apply-update")[0]), `{"name":"pdf-tools","scope":"global","projectRoot":null,"confirm":true}`)
	wait(t, p, "the update's message", func() bool { return p.HasText("Skill 同步成功") })

	click(t, p, "接受改名")
	wait(t, p, "the rename", func() bool { return p.HasText("已將 `old-notes` 改名為 `release-notes`。") })
	same(t, body(rec.sent("POST", "skills/accept-rename")[0]), `{"oldName":"old-notes","newName":"release-notes","scope":"global","projectRoot":null,"confirm":true}`)
}

func TestSourcePrune(t *testing.T) {
	imported := 0
	var refuse, cleaned atomic.Bool
	refuse.Store(true)
	p, rec := open(t, stub.Options{}, detail(&imported), func(c call) (int, string, bool) {
		switch {
		case c.path != "skills/prune-lock":
		case c.body["confirm"] != true:
			return 200, `{"pruned":[],"dryRun":true,"error":null}`, cleaned.Load()
		case refuse.Load():
			return 500, `{"error":"lock is busy","code":"INTERNAL"}`, true
		default:
			cleaned.Store(true)
		}
		return 0, "", false
	})
	wait(t, p, "the orphans", func() bool { return p.HasText("找到孤兒 lock") })
	confirmed := func() (out []call) {
		for _, c := range rec.sent("POST", "skills/prune-lock") {
			if c.body["confirm"] == true {
				out = append(out, c)
			}
		}
		return out
	}

	// The orphan banner's button comes first of the two named so.
	pressNth(t, p, ui.RoleButton, "清理", 0)
	wait(t, p, "the refusal", func() bool { return p.HasText("無法清理孤兒 lock。") })
	shows(t, p, "lock is busy", "找到孤兒 lock")

	refuse.Store(false)
	pressNth(t, p, ui.RoleButton, "清理", 0)
	wait(t, p, "the prune", func() bool { return p.HasText("已清理 2 個孤兒 lock。") })
	wait(t, p, "the banner to go", func() bool { return !p.HasText("找到孤兒 lock") })
	if sent := confirmed(); len(sent) != 2 {
		t.Fatalf("pruned %d times", len(sent))
	}
	same(t, body(confirmed()[1]), `{"scope":"global","projectRoot":null,"confirm":true}`)
}

func TestSourcePruneUnknown(t *testing.T) {
	imported := 0
	var fail atomic.Bool
	fail.Store(true)
	p, _ := open(t, stub.Options{Empty: true}, detail(&imported), func(c call) (int, string, bool) {
		return 200, `{"pruned":[],"dryRun":true,"error":"lock is unreadable"}`, c.path == "skills/prune-lock" && fail.Load()
	})
	wait(t, p, "the failure", func() bool { return p.HasText("無法檢查孤兒 lock。") })
	fail.Store(false)
	click(t, p, "重試")
	wait(t, p, "the answer", func() bool { return p.HasText("此來源無法作為 repo 比對") })
	hides(t, p, "無法檢查孤兒 lock。")
}

func TestSourceUpdateAll(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("pdf-tools") })
	click(t, p, "全部更新")
	wait(t, p, "the message", func() bool { return p.HasText("已更新 1 個技能。") })
	sent := rec.sent("POST", "skills/apply-updates")
	if len(sent) != 1 {
		t.Fatalf("updated %d times", len(sent))
	}
	same(t, body(sent[0]), `{"source":"https://github.com/acme/agent-skills","names":["pdf-tools"],"scope":"global","projectRoot":null,"confirm":true}`)
}

func TestSourceCleanAll(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("legacy-helper") })
	click(t, p, "全部清理")
	wait(t, p, "the message", func() bool { return p.HasText("已清理 1 個已移除技能。") })
	sent := rec.sent("DELETE", "agents/claude/skills/legacy-helper")
	if len(sent) != 1 || sent[0].query != "all_agents=true&confirm=true&scope=global" {
		t.Errorf("deleted as %+v", sent)
	}
}

func TestSourceSelection(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("pdf-tools-extra") })

	click(t, p, "全選")
	shows(t, p, "安裝已選取 (2)")
	click(t, p, "清除")
	shows(t, p, "全部安裝", "全選")
	hides(t, p, "安裝已選取 (2)")
	click(t, p, "選取 pdf-tools-extra")
	shows(t, p, "安裝已選取 (1)")
	click(t, p, "全選", "清除")

	// Cancelling the confirmation installs nothing.
	click(t, p, "全部安裝")
	shows(t, p, "pdf-tools-extra, 繁體中文技術寫作指引")
	click(t, p, "取消")
	hides(t, p, "確認安裝")
	if n := len(rec.sent("POST", "skills/git/scan")); n != 0 {
		t.Fatalf("cancelled, yet scanned %d times", n)
	}

	click(t, p, "全部安裝", "Claude Code", "確認安裝")
	wait(t, p, "the install", func() bool { return len(rec.sent("POST", "skills/git/install")) == 1 })
	same(t, body(rec.sent("POST", "skills/git/install")[0]), `{"session_id":"session-1","skill_paths":["skills/pdf-tools-extra","skills/繁體中文技術寫作指引"],"agents":["claude"],"scope":"global","project_root":null}`)

	// One row's own button asks about that skill alone.
	press(t, p, ui.RoleButton, "安裝")
	click(t, p, "Codex", "確認安裝")
	wait(t, p, "the second install", func() bool { return len(rec.sent("POST", "skills/git/install")) == 2 })
	same(t, body(rec.sent("POST", "skills/git/install")[1]), `{"session_id":"session-1","skill_paths":["skills/pdf-tools-extra"],"agents":["codex"],"scope":"global","project_root":null}`)
}

func TestSourceFolds(t *testing.T) {
	imported := 0
	p, _ := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("pdf-tools") })
	const long = "a-very-long-skill-name-that-keeps-going"
	shown := func() bool {
		return slices.ContainsFunc(p.Texts(), func(s string) bool { return strings.HasPrefix(s, long) })
	}
	if shown() {
		t.Fatal("up-to-date skills start open")
	}
	press(t, p, ui.RoleButton, "已安裝最新")
	if !shown() {
		t.Errorf("the section did not open: %q", p.Texts())
	}
	press(t, p, ui.RoleButton, "已安裝最新")
	if shown() {
		t.Error("the section did not close")
	}
}

// Every way from the source view to the binding dialog, and out of it.
func TestSourceBinding(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("private-notes") })

	press(t, p, ui.RoleButton, "綁定憑證") // the row that failed to authenticate
	shows(t, p, "將憑證綁定到來源")
	click(t, p, "取消")
	hides(t, p, "將憑證綁定到來源")

	click(t, p, "設定憑證", "新增憑證並綁定")
	shows(t, p, "在 GitHub 生成 →")
	click(t, p, "取消") // the dialog on top
	hides(t, p, "在 GitHub 生成 →")
	if n := len(rec.sent("POST", "credentials")) + len(rec.sent("PUT", "credentials/source-bindings")); n != 0 {
		t.Fatalf("cancelled, yet wrote %d times", n)
	}

	click(t, p, "新增憑證並綁定")
	fill(t, p, "權杖", "ghp_topsecret123")
	click(t, p, "建立")
	wait(t, p, "the binding", func() bool { return p.HasText("憑證已綁定到來源") })
	// The host of the source is offered as the name.
	same(t, body(rec.sent("POST", "credentials")[0]), `{"name":"github.com","token":"ghp_topsecret123"}`)
	same(t, body(rec.sent("PUT", "credentials/source-bindings")[0]), `{"source":"https://github.com/acme/agent-skills","credentialId":"cred-new"}`)
	hides(t, p, "將憑證綁定到來源")
}

func TestSourceClean(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), nil)
	wait(t, p, "the diff", func() bool { return p.HasText("legacy-helper") })
	pressNth(t, p, ui.RoleButton, "清理", 1)
	wait(t, p, "the delete", func() bool { return p.HasText("已清理 `legacy-helper`。") })
	sent := rec.sent("DELETE", "agents/claude/skills/legacy-helper")
	if len(sent) != 1 || sent[0].query != "all_agents=true&confirm=true&scope=global" {
		t.Errorf("deleted as %+v", sent)
	}
}

func TestSourceInstall(t *testing.T) {
	imported := 0
	p, rec := open(t, stub.Options{}, detail(&imported), func(c call) (int, string, bool) {
		return 200, `{"results":[{"name":"pdf-tools-extra","agent":"claude","success":true,"error":null},{"name":"pdf-tools-extra","agent":"codex","success":false,"error":"already exists"}]}`, c.path == "skills/git/install"
	})
	wait(t, p, "the diff", func() bool { return p.HasText("pdf-tools-extra") })

	click(t, p, "全選", "安裝已選取 (2)")
	shows(t, p, "pdf-tools-extra, 繁體中文技術寫作指引")
	// Nothing is picked beforehand.
	click(t, p, "確認安裝")
	if n := len(rec.sent("POST", "skills/git/scan")); n != 0 {
		t.Fatalf("installed without an agent: %d scans", n)
	}
	click(t, p, "Claude Code", "Gemini CLI / OpenCode", "確認安裝")
	wait(t, p, "the install", func() bool { return p.HasText("codex") })
	same(t, body(rec.sent("POST", "skills/git/scan")[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":null,"branch":"main","session_id":null}`)
	same(t, body(rec.sent("POST", "skills/git/install")[0]), `{"session_id":"session-1","skill_paths":["skills/pdf-tools-extra","skills/繁體中文技術寫作指引"],"agents":["claude","gemini","opencode"],"scope":"global","project_root":null}`)
	shows(t, p, "有 1 個安裝目標失敗。", "pdf-tools-extra (codex): already exists")
}

func TestSourceStates(t *testing.T) {
	t.Run("needs a credential", func(t *testing.T) {
		imported, bound := 0, false
		p, rec := open(t, stub.Options{}, detail(&imported), func(c call) (int, string, bool) {
			if c.path == "credentials/source-bindings" && c.method == "PUT" {
				bound = true
			}
			return 200, `{"source":"x","needsCredential":true,"skills":[]}`, c.path == "skills/sources/diff" && !bound
		})
		wait(t, p, "the diff", func() bool { return p.HasText("綁定憑證") })
		click(t, p, "綁定憑證")
		shows(t, p, repoURL)
		press(t, p, ui.RolePopUpButton, "憑證")
		click(t, p, "github.com")
		press(t, p, ui.RoleButton, "綁定")
		wait(t, p, "the rows", func() bool { return p.HasText("pdf-tools") })
		same(t, body(rec.sent("PUT", "credentials/source-bindings")[0]), `{"source":"https://github.com/acme/agent-skills","credentialId":"c1"}`)
	})
	t.Run("uncheckable", func(t *testing.T) {
		imported := 0
		p, _ := open(t, stub.Options{}, detail(&imported), func(c call) (int, string, bool) {
			return 200, `{"source":"x","needsCredential":false,"uncheckableReason":"network unreachable","skills":[]}`, c.path == "skills/sources/diff"
		})
		wait(t, p, "the diff", func() bool { return p.HasText("network unreachable") })
		hides(t, p, "pdf-tools")
	})
	t.Run("failed read", func(t *testing.T) {
		imported, fail := 0, true
		p, _ := open(t, stub.Options{}, detail(&imported), func(c call) (int, string, bool) {
			return 500, `{"error":"clone failed","code":"INTERNAL"}`, c.path == "skills/sources/diff" && fail
		})
		wait(t, p, "the error", func() bool { return p.HasText("clone failed") })
		fail = false
		click(t, p, "重試")
		wait(t, p, "the rows", func() bool { return p.HasText("pdf-tools") })
	})
	t.Run("checking", func(t *testing.T) {
		imported := 0
		p, _ := open(t, stub.Options{Delay: 3600e9}, detail(&imported), nil)
		p.Advance(3e9)
		if !slices.ContainsFunc(p.Texts(), regexp.MustCompile(`^檢查來源中… \d+s$`).MatchString) {
			t.Errorf("no running check: %q", p.Texts())
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		imported := 0
		p, _ := open(t, stub.Options{Empty: true}, detail(&imported), nil)
		wait(t, p, "the empty state", func() bool { return p.HasText("此來源無法作為 repo 比對") })
	})
}
