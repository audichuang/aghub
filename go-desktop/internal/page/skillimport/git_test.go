package skillimport_test

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const repoURL = "https://github.com/acme/agent-skills"

func gitPanel(done *int) func(*page.Env) {
	return func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{OnDone: func() { *done++ }})
	}
}

func TestGitImport(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{}, gitPanel(&done), nil)

	click(t, p, "掃描")
	shows(t, p, "請輸入 URL。")
	fill(t, p, "倉庫網址", "http://github.com/acme/agent-skills")
	click(t, p, "掃描")
	// The reason it is refused shows: only https will do.
	shows(t, p, "請輸入有效的 URL。 https://github.com/owner/repo")
	if n := len(rec.sent("POST", "skills/git/scan")); n != 0 {
		t.Fatalf("a bad address sent %d scans", n)
	}
}

func TestGitImportFlow(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL, OnDone: func() { done++ }})
	}, nil)

	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	scans := rec.sent("POST", "skills/git/scan")
	same(t, body(scans[0]), `{"url":"https://github.com/acme/agent-skills","credential_id":null,"branch":null,"session_id":null}`)
	shows(t, p, "繁體中文技術寫作指引", "奧迪", "v0.3.0",
		// pdf-tools is installed for two agents as plain copies.
		"/Users/demo/.claude/skills/pdf-tools/SKILL.md", "Gemini CLI + OpenCode")

	click(t, p, "取消全選")
	click(t, p, "release-checklist")
	// Unchecking one agent of a shared directory takes the other with it.
	click(t, p, "Gemini CLI")
	click(t, p, "安裝已選")
	wait(t, p, "the results", func() bool { return p.HasText("再次匯入") })
	installs := rec.sent("POST", "skills/git/install")
	same(t, body(installs[0]), `{"session_id":"session-1","skill_paths":["skills/release-checklist"],"agents":["claude","codex","pi","acme-internal"],"scope":"global","project_root":null}`)
	shows(t, p, "3 已安裝, 1 失敗", "codex: a skill named release-checklist already exists")

	click(t, p, "再次匯入")
	hides(t, p, "再次匯入", "release-checklist")
	click(t, p, "掃描")
	wait(t, p, "the second scan", func() bool { return p.HasText("release-checklist") })
}

func TestGitImportNotAnAddress(t *testing.T) {
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: "acme/agent-skills"})
	}, nil)
	click(t, p, "掃描")
	shows(t, p, "請輸入有效的 URL。")
	hides(t, p, "https://github.com/owner/repo")
	if n := len(rec.sent("POST", "skills/git/scan")); n != 0 {
		t.Fatalf("a bad address sent %d scans", n)
	}
}

// The box, the row and the preview button sit on one another.
func TestGitImportRowClicks(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL, OnDone: func() { done++ }})
	}, nil)
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
	click(t, p, "取消全選")
	press(t, p, ui.RoleCheckBox, "release-checklist")
	press(t, p, ui.RoleCheckBox, "pdf-tools")
	press(t, p, ui.RoleCheckBox, "pdf-tools")
	// The preview of the first row's skill leaves its box alone.
	press(t, p, ui.RoleButton, "描述")
	shows(t, p, "anthropic")
	p.Key(0, ui.KeyEscape)
	p.Settle(t)
	click(t, p, "安裝已選")
	wait(t, p, "the install", func() bool { return len(rec.sent("POST", "skills/git/install")) == 1 })
	same(t, body(rec.sent("POST", "skills/git/install")[0]), `{"session_id":"session-1","skill_paths":["skills/release-checklist"],"agents":["claude","codex","gemini","opencode","pi","acme-internal"],"scope":"global","project_root":null}`)
}

func TestGitImportFailures(t *testing.T) {
	done := 0
	scanFails, installFails := true, true
	p, rec := open(t, stub.Options{}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL, OnDone: func() { done++ }})
	}, func(c call) (int, string, bool) {
		switch {
		case c.path == "skills/git/scan" && scanFails:
			return 401, `{"error":"authentication failed for https://ghp_secret@github.com/acme/agent-skills","code":"GIT_AUTH"}`, true
		case c.path == "skills/git/install" && installFails:
			return 404, `{"error":"Session not found or expired","code":"SESSION_NOT_FOUND"}`, true
		}
		return 0, "", false
	})

	click(t, p, "掃描")
	wait(t, p, "the scan's error", func() bool { return p.HasText("掃描倉庫失敗") })
	shows(t, p, "authentication failed for https://github.com/acme/agent-skills")
	for _, text := range p.Texts() {
		if strings.Contains(text, "ghp_secret") {
			t.Errorf("a token is on screen: %q", text)
		}
	}

	scanFails = false
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return p.HasText("安裝已選") })
	click(t, p, "安裝已選")
	wait(t, p, "the refusal", func() bool { return p.HasText("Session not found or expired") })
	// Still choosing, with everything as it was.
	shows(t, p, "release-checklist", "安裝已選")

	// A branch is scanned within the session.
	press(t, p, ui.RolePopUpButton, "分支")
	click(t, p, "next")
	wait(t, p, "the branch", func() bool { return len(rec.sent("POST", "skills/git/scan")) == 3 })
	same(t, body(rec.sent("POST", "skills/git/scan")[2]), `{"url":"https://github.com/acme/agent-skills","credential_id":null,"branch":"next","session_id":"session-1"}`)
}

func TestGitImportCoverageFailure(t *testing.T) {
	done := 0
	p, rec := open(t, stub.Options{Broken: "skills/coverage"}, func(e *page.Env) {
		skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: repoURL, OnDone: func() { done++ }})
	}, nil)
	click(t, p, "掃描")
	wait(t, p, "the error", func() bool { return p.HasText("500 Internal Server Error") })
	hides(t, p, "所有可用的 agent 都直接讀取")
	click(t, p, "安裝已選")
	if n := len(rec.sent("POST", "skills/git/install")); n != 0 {
		t.Fatalf("installed %d times without knowing where", n)
	}
}

// The token goes to the server and is never on screen, even when the refusal
// quotes it.
func TestGitImportNewToken(t *testing.T) {
	refuse := true
	done := 0
	p, rec := open(t, stub.Options{}, gitPanel(&done), func(c call) (int, string, bool) {
		if c.method == "POST" && c.path == "credentials" && refuse {
			return 400, `{"error":"token ghp_topsecret0123456789abcdefghijklmnopqr was rejected","code":"INVALID_INPUT"}`, true
		}
		return 0, "", false
	})

	click(t, p, "私有倉庫？")
	press(t, p, ui.RolePopUpButton, "憑證")
	click(t, p, "新增 Token…", "建立")
	shows(t, p, "請輸入憑證名稱。", "請輸入 GitHub 權杖。")
	fill(t, p, "名稱", "gitlab.example.com")
	fill(t, p, "權杖", "ghp_topsecret0123456789abcdefghijklmnopqr")
	click(t, p, "建立")
	wait(t, p, "the refusal", func() bool { return p.HasText("was rejected") })
	for _, text := range p.Texts() {
		// What is too long for a line has places for it to end.
		if strings.Contains(strings.ReplaceAll(text, "\u200b", ""), "ghp_topsecret0123456789abcdefghijklmnopqr") {
			t.Errorf("the token is on screen: %q", text)
		}
	}
	// What was typed stays for another try.
	refuse = false
	click(t, p, "建立")
	wait(t, p, "the credential", func() bool { return len(rec.sent("POST", "credentials")) == 2 && !p.HasText("新增憑證") })
	same(t, body(rec.sent("POST", "credentials")[1]), `{"name":"gitlab.example.com","token":"ghp_topsecret0123456789abcdefghijklmnopqr"}`)

	fill(t, p, "倉庫網址", "https://gitlab.example.com/team/skills")
	click(t, p, "掃描")
	wait(t, p, "the scan", func() bool { return len(rec.sent("POST", "skills/git/scan")) == 1 })
	same(t, body(rec.sent("POST", "skills/git/scan")[0]), `{"url":"https://gitlab.example.com/team/skills","credential_id":"cred-new","branch":null,"session_id":null}`)
}
