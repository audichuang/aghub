package skillimport_test

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// What other pages have on screen is asked for again after each write.
func TestWritesRefresh(t *testing.T) {
	const (
		list, lock, checks, sources, diff = "agents/all/skills", "skills/lock/global", "skills/check-updates", "skills/sources", "skills/sources/diff"
		stored                            = "credentials"
	)
	source := func(e *page.Env) { detail(new(int))(e) }
	ready := func(p pagetest.Page) {
		wait(t, p, "the diff", func() bool { return p.HasText("legacy-helper") })
	}
	var shown *ui.Signal[bool]
	for name, c := range map[string]struct {
		view  func(*page.Env)
		write string // the request, as "METHOD path"
		run   func(pagetest.Page)
		want  []string
	}{
		"create": {func(e *page.Env) { skillimport.CreatePanel(e, skillimport.CreateOptions{}) }, "POST agents/claude/skills", func(p pagetest.Page) {
			fill(t, p, "技能名稱", "release-notes")
			fill(t, p, "描述", "寫發版說明")
			fill(t, p, "內容", "# Steps")
			click(t, p, "建立")
		}, []string{list, lock}},
		"git install": {gitPanel(new(int)), "POST skills/git/install", func(p pagetest.Page) {
			fill(t, p, "倉庫網址", repoURL)
			click(t, p, "掃描")
			wait(t, p, "the scan", func() bool { return p.HasText("release-checklist") })
			click(t, p, "安裝已選")
		}, []string{list, lock}},
		"token": {gitPanel(new(int)), "POST credentials", func(p pagetest.Page) {
			click(t, p, "私有倉庫？")
			press(t, p, ui.RolePopUpButton, "憑證")
			click(t, p, "新增 Token…")
			fill(t, p, "名稱", "work")
			fill(t, p, "權杖", "ghp_x")
			click(t, p, "建立")
		}, []string{stored, checks, sources}},
		"sync": {syncDialog(&shown), "POST skills/git/sync", func(p pagetest.Page) {
			click(t, p, "掃描")
			wait(t, p, "the match", func() bool { return p.HasText("anthropic") })
			click(t, p, "確認")
		}, []string{list, lock, checks}},
		"update": {source, "POST skills/apply-update", func(p pagetest.Page) {
			ready(p)
			click(t, p, "更新")
		}, []string{list, lock, checks, sources, diff}},
		"update all": {source, "POST skills/apply-updates", func(p pagetest.Page) {
			ready(p)
			click(t, p, "全部更新")
		}, []string{list, lock, checks, sources, diff}},
		"rename": {source, "POST skills/accept-rename", func(p pagetest.Page) {
			ready(p)
			click(t, p, "接受改名")
		}, []string{list, lock, checks, sources, diff}},
		"clean": {source, "DELETE agents/claude/skills/legacy-helper", func(p pagetest.Page) {
			ready(p)
			pressNth(t, p, ui.RoleButton, "清理", 1)
		}, []string{list, lock, checks, sources, diff}},
		"clean all": {source, "DELETE agents/claude/skills/legacy-helper", func(p pagetest.Page) {
			ready(p)
			click(t, p, "全部清理")
		}, []string{list, lock, checks, sources, diff}},
		"prune": {source, "POST skills/prune-lock", func(p pagetest.Page) {
			ready(p)
			pressNth(t, p, ui.RoleButton, "清理", 0)
		}, []string{list, lock, checks, sources, diff}},
		"source install": {source, "POST skills/git/install", func(p pagetest.Page) {
			ready(p)
			click(t, p, "全選", "安裝已選取 (2)", "Claude Code", "確認安裝")
		}, []string{list, lock, checks, sources, diff}},
	} {
		t.Run(name, func(t *testing.T) {
			p, rec := open(t, stub.Options{}, func(e *page.Env) {
				page.Use(e, query.SkillList(e.API, "global", ""))
				page.Use(e, query.GlobalSkillLock(e.API))
				page.Use(e, query.SkillSources(e.API, "global", ""))
				page.Use(e, query.Credentials(e.API))
				page.Use(e, query.UpdateChecks(e.API, "global", "", false, nil))
				c.view(e)
			}, nil)
			c.run(p)
			// again is what was asked for once more after the write.
			again := func() (out []string) {
				rec.mu.Lock()
				defer rec.mu.Unlock()
				wrote := false
				for _, r := range rec.calls {
					switch {
					case r.method+" "+r.path == c.write && (r.path != "skills/prune-lock" || r.body["confirm"] == true):
						wrote = true
					case wrote && r.method == "GET":
						out = append(out, r.path)
					}
				}
				return out
			}
			missing := func() []string {
				got := again()
				return slices.DeleteFunc(slices.Clone(c.want), func(path string) bool { return slices.Contains(got, path) })
			}
			for deadline := time.Now().Add(5 * time.Second); len(missing()) > 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("not asked for again: %q; only %q", missing(), again())
				}
				p.Advance(50 * time.Millisecond)
			}
		})
	}
}
