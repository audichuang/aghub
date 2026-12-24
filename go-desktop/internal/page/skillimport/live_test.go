package skillimport_test

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// TestLive presses through the panels over a real aghub-api, which it writes
// to: only ever run it over the temp home of
//
//	scripts/real-api.sh bash -c 'AGHUB_TEST_API=$API go test ./internal/page/skillimport -run Live -v'
func TestLive(t *testing.T) {
	address := os.Getenv("AGHUB_TEST_API")
	if address == "" {
		t.Skip("AGHUB_TEST_API is not set")
	}
	upstream, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	const samples = "https://github.com/anthropics/skills"
	live := func(t *testing.T, view func(*page.Env)) pagetest.Page {
		p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) { view(e) }, stub.Options{Upstream: upstream}, nil)
		p.Resize(1200, 6000)
		return p
	}

	t.Run("create", func(t *testing.T) {
		done := false
		p := live(t, func(e *page.Env) {
			skillimport.CreatePanel(e, skillimport.CreateOptions{OnDone: func() { done = true }})
		})
		fill(t, p, "技能名稱", "live-notes")
		fill(t, p, "描述", "寫發版說明")
		fill(t, p, "內容", "# Steps")
		click(t, p, "建立")
		wait(t, p, "the skill", func() bool { return done })
	})
	t.Run("folder", func(t *testing.T) {
		folder := filepath.Join(t.TempDir(), "live-folder")
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("---\nname: live-folder\ndescription: From a folder.\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		done := false
		p := live(t, func(e *page.Env) {
			skillimport.ImportFolderPanel(e, skillimport.FolderOptions{
				OnDone: func() { done = true }, Pick: func(bool) (string, error) { return folder, nil },
			})
		})
		click(t, p, "資料夾")
		wait(t, p, "the path", func() bool { return p.HasText(folder) })
		click(t, p, "匯入")
		wait(t, p, "the import", func() bool { return done })
	})
	t.Run("repository", func(t *testing.T) {
		p := live(t, func(e *page.Env) {
			skillimport.ImportGitPanel(e, skillimport.GitOptions{InitialURL: samples})
		})
		click(t, p, "掃描")
		waitLong(t, p, "the scan", func() bool { return p.HasText("安裝已選") || p.HasText("Credential storage") })
		if p.HasText("Credential storage") {
			shows(t, p, "掃描")
			t.Skip("an isolated aghub-api without a keychain refuses to scan")
		}
		click(t, p, "取消全選")
		press(t, p, ui.RoleCheckBox, "xlsx")
		click(t, p, "安裝已選")
		waitLong(t, p, "the install", func() bool { return p.HasText("再次匯入") })
		shows(t, p, "安裝成功", "xlsx")
	})
	t.Run("source", func(t *testing.T) {
		p := live(t, func(e *page.Env) {
			skillimport.SourceDetail(e, skillimport.SourceOptions{Row: skillimport.SourceRow{Source: "anthropics/skills", SourceURL: samples, SourceType: "github", Scope: "global"}})
		})
		waitLong(t, p, "the diff", func() bool { return p.HasText("webapp-testing") || p.HasText("無法檢查此來源") })
		if p.HasText("無法檢查此來源") {
			t.Skip("an isolated aghub-api without a keychain cannot check a source")
		}
		for _, info := range p.AccessAll() {
			if info.Role == ui.RoleCheckBox && strings.Contains(info.Name, "webapp-testing") {
				p.ClickAt(info.Bounds.Center())
				p.Settle(t)
				break
			}
		}
		click(t, p, "安裝已選取 (1)", "Claude Code", "確認安裝")
		waitLong(t, p, "the install", func() bool {
			return !p.HasText("確認安裝") && !slices.ContainsFunc(p.AccessAll(), func(i ui.AccessInfo) bool {
				return i.Role == ui.RoleCheckBox && strings.Contains(i.Name, "webapp-testing")
			})
		})
	})
}

// waitLong is wait for what clones a repository.
func waitLong(t *testing.T, p pagetest.Page, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		p.Advance(50 * time.Millisecond)
		if done() {
			return
		}
	}
	t.Fatalf("waiting for %s: %q", what, p.Texts())
}
