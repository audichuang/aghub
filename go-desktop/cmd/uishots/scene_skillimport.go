package main

// The panels, the source view and the dialogs of the skillimport package.
// Nothing shows them in the app yet, so each is driven in a window of its own,
// laid out where the app puts it, and the picture of that window is the scene.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The detail pane of the skills page, beside the sidebar and the list.
const skillimportLeft, skillimportTop = 560, 32

// An answer in place of the recordings; status 0 holds the request for ever.
type skillimportAnswer struct {
	method, path, body string
	status             int
}

type skillimportStep func(*ui.Tester) error

func skillimportClick(labels ...string) skillimportStep {
	return func(tt *ui.Tester) error {
		for _, label := range labels {
			if err := tt.Click(label); err != nil {
				return fmt.Errorf("%w: %s", err, label)
			}
			skillimportWait(tt, nil)
		}
		return nil
	}
}

// skillimportPick clicks the control of role and name, where a label shares it.
func skillimportPick(role ui.AccessRole, name string) skillimportStep {
	return func(tt *ui.Tester) error {
		for _, info := range tt.AccessAll() {
			if info.Role == role && info.Name == name {
				tt.ClickAt(info.Bounds.Center())
				skillimportWait(tt, nil)
				return nil
			}
		}
		return fmt.Errorf("no control named %q", name)
	}
}

func skillimportType(label, text string) skillimportStep {
	return func(tt *ui.Tester) error {
		if err := skillimportClick(label)(tt); err != nil {
			return err
		}
		tt.Type(text)
		skillimportWait(tt, nil)
		return nil
	}
}

// skillimportScroll wheels the panel to its end, as far as a user would have to
// for what is under the window.
func skillimportScroll(tt *ui.Tester) error {
	for range 20 {
		tt.Wheel(ui.Point{X: (skillimportLeft + width) / 2, Y: height / 2}, 0, 400, true, 0)
		tt.Advance(50 * time.Millisecond)
	}
	return nil
}

// skillimportWait lets answers arrive, which takes real time and frames.
func skillimportWait(tt *ui.Tester, env *page.Env) {
	quiet := 0
	for range 300 {
		tt.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
		if env == nil || !env.Busy() {
			quiet++
		}
		if quiet >= 20 {
			return
		}
	}
}

func skillimportScene(name string, o stub.Options, answers []skillimportAnswer, view func(*page.Env), steps ...skillimportStep) scene {
	o.Page = "skillimport"
	themes := 0
	return scene{name: "skillimport-" + name, view: func() func() {
		// The runner renders light, then dark.
		dark := themes%2 == 1
		themes++
		recorded := stub.New(o)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, a := range answers {
				if r.Method != a.method || r.URL.Path != "/api/v1/"+a.path {
					continue
				}
				if a.status == 0 {
					// The server sees the client leave only once the body is read.
					io.Copy(io.Discard, r.Body)
					<-r.Context().Done()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(a.status)
				io.WriteString(w, a.body)
				return
			}
			recorded.ServeHTTP(w, r)
		}))
		defer func() {
			server.CloseClientConnections()
			server.Close()
		}()
		// Never the installed app's preferences.
		dir, err := os.MkdirTemp("", "aghub-uishots-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		prefs := store.Open(filepath.Join(dir, "store.json"))
		if err := prefs.Migrate(); err != nil {
			panic(err)
		}
		env := page.NewEnv(i18n.Load("zh-Hant"), api.New(server.URL+"/api/v1"), prefs)
		tt := ui.NewTester(func() {
			kit.Themes(ui.Current())
			env.Mount()
			kit.Toasts("Close")
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(kit.SurfaceSecondary)).Children(func() {
				ui.Column().Style(s.Width(s.Px(skillimportLeft)), s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Padding(skillimportTop, 0, 0, 0), s.Align(s.Stretch)).Children(func() {
					view(env)
				})
			})
		}, width, height)
		defer tt.Close()
		tt.SetLocale("en-US")
		tt.SetDark(dark)
		// A held read never ends, so only a scene without one waits for quiet.
		busy := env
		for _, a := range answers {
			if a.status == 0 {
				busy = nil
			}
		}
		skillimportWait(tt, busy)
		for _, step := range steps {
			if err := step(tt); err != nil {
				panic(fmt.Errorf("skillimport-%s: %w: %q", name, err, tt.Texts()))
			}
		}
		// Off the panel, or what a step left under the pointer shows its hover
		// and tooltip.
		tt.MoveTo(ui.Point{X: 1, Y: 1})
		skillimportWait(tt, busy)
		img := ui.NewBitmap(tt.Image())
		return func() {
			ui.Image(img).Style(s.Width(s.Px(width)), s.Height(s.Px(height)))
		}
	}}
}

func init() {
	const repo = "https://github.com/acme/agent-skills"
	held := func(method, path string) []skillimportAnswer {
		return []skillimportAnswer{{method: method, path: path}}
	}
	refused := func(method, path, why string) []skillimportAnswer {
		return []skillimportAnswer{{method: method, path: path, status: 500, body: fmt.Sprintf(`{"error":%q,"code":"INTERNAL"}`, why)}}
	}
	var none stub.Options

	create := func(e *page.Env) { skillimport.CreatePanel(e, skillimport.CreateOptions{}) }
	filled := []skillimportStep{
		skillimportType("技能名稱", "release-notes-繁體中文的發版說明-with-a-very-long-name"),
		skillimportType("描述", "寫發版說明"),
		skillimportType("內容", "# Steps"),
	}
	folder := func(e *page.Env) {
		skillimport.ImportFolderPanel(e, skillimport.FolderOptions{Pick: func(bool) (string, error) { return "/Users/demo/下載/我的技能.skill", nil }})
	}
	git := func(e *page.Env) { skillimport.ImportGitPanel(e, skillimport.GitOptions{}) }
	scanned := []skillimportStep{skillimportType("倉庫網址", repo), skillimportClick("掃描")}
	source := func(e *page.Env) {
		skillimport.SourceDetail(e, skillimport.SourceOptions{Row: skillimport.SourceRow{
			Source: "acme/agent-skills", SourceURL: repo, SourceType: "github", IsPrivate: true, Scope: "global",
		}})
	}
	needs := []skillimportAnswer{{method: "GET", path: "skills/sources/diff", status: 200, body: `{"source":"x","needsCredential":true,"skills":[]}`}}
	binding := skillimportPick(ui.RoleButton, "綁定憑證")
	syncDialog := func(e *page.Env) {
		scope := api.ConfigSource("global")
		path := "/Users/demo/.claude/skills/pdf-tools/SKILL.md"
		skillimport.SyncDialog(e, ui.NewSignal(true), skillimport.SyncOptions{
			Items:     []api.SkillResponse{{Name: "pdf-tools", Source: &scope, SourcePath: &path}},
			SourceURL: repo, SkillPath: "skills/pdf-tools/SKILL.md",
		})
	}
	install := func(e *page.Env) {
		results := ui.NewSignalFunc([]logic.InstallResult(nil), func(a, b []logic.InstallResult) bool { return false })
		skillimport.InstallModal(e, ui.NewSignal(true), skillimport.InstallModalOptions{
			Name: "pdf-tools", Source: "github/acme/agent-skills", ToProject: ui.NewSignal(false), Project: ui.NewSignal(""), Results: results,
			OnConfirm: func() {
				results.Set([]logic.InstallResult{
					{AgentID: "claude", DisplayName: "Claude Code", Status: "success"},
					{AgentID: "codex", DisplayName: "Codex", Status: "error", Error: "a skill named pdf-tools already exists"},
					{AgentID: "cursor", DisplayName: "Cursor", Status: "pending"},
				})
			},
		})
	}
	token := []skillimportStep{skillimportClick("私有倉庫？"), skillimportPick(ui.RolePopUpButton, "憑證"), skillimportClick("新增 Token…")}

	scenes = append(scenes,
		skillimportScene("create", none, nil, create),
		skillimportScene("create-bottom", none, nil, create, skillimportScroll),
		skillimportScene("create-invalid", none, nil, create, skillimportClick("建立")),
		skillimportScene("create-partial", none, refused("POST", "agents/codex/skills", "a skill of that name exists"), create,
			append(filled, skillimportClick("Codex", "建立"))...),
		skillimportScene("create-pending", none, held("POST", "agents/claude/skills"), create, append(filled, skillimportClick("建立"))...),
		skillimportScene("folder", none, nil, folder),
		skillimportScene("folder-invalid", none, nil, folder, skillimportClick("匯入")),
		skillimportScene("folder-picked", none, nil, folder, skillimportClick("檔案")),
		skillimportScene("git", none, nil, git),
		skillimportScene("git-invalid", none, nil, git, skillimportType("倉庫網址", "http://github.com/acme/agent-skills"), skillimportClick("掃描")),
		skillimportScene("git-private", none, nil, git, skillimportClick("私有倉庫？")),
		skillimportScene("git-token", none, nil, git, token...),
		skillimportScene("git-scanning", none, held("POST", "skills/git/scan"), git, scanned...),
		skillimportScene("git-error", none, refused("POST", "skills/git/scan", "repository not found"), git, scanned...),
		skillimportScene("git-select", none, nil, git, scanned...),
		// The rest of the second card: the collision warning, the agents and the buttons.
		skillimportScene("git-select-bottom", none, nil, git, append(scanned, skillimportScroll)...),
		skillimportScene("git-preview", none, nil, git, append(scanned, skillimportPick(ui.RoleButton, "描述"))...),
		skillimportScene("git-installing", none, held("POST", "skills/git/install"), git, append(scanned, skillimportScroll, skillimportClick("安裝已選"))...),
		skillimportScene("git-results", none, nil, git, append(scanned, skillimportScroll, skillimportClick("安裝已選"))...),
		skillimportScene("source", none, nil, source),
		skillimportScene("source-loading", none, held("GET", "skills/sources/diff"), source),
		skillimportScene("source-error", stub.Options{Broken: "skills/sources/diff"}, nil, source),
		skillimportScene("source-empty", none, []skillimportAnswer{{method: "GET", path: "skills/sources/diff", status: 200, body: `{"source":"x","needsCredential":false,"skills":[]}`}}, source),
		skillimportScene("source-nothing", stub.Options{Empty: true}, nil, source),
		skillimportScene("source-credential", none, needs, source),
		skillimportScene("source-binding", none, needs, source, binding),
		skillimportScene("source-confirm", none, nil, source, skillimportClick("全選", "安裝已選取 (2)")),
		skillimportScene("source-confirm-picked", none, nil, source, skillimportClick("全選", "安裝已選取 (2)"),
			skillimportPick(ui.RoleCheckBox, "Claude Code"), skillimportPick(ui.RoleCheckBox, "Gemini CLI / OpenCode")),
		skillimportScene("sync", none, nil, syncDialog),
		skillimportScene("sync-matched", none, nil, syncDialog, skillimportClick("掃描")),
		skillimportScene("sync-preview", none, nil, syncDialog, skillimportClick("掃描"), skillimportPick(ui.RoleButton, "pdf-tools")),
		skillimportScene("sync-notfound", stub.Options{Empty: true}, nil, syncDialog, skillimportClick("掃描")),
		skillimportScene("sync-error", none, refused("POST", "skills/git/scan", "repository not found"), syncDialog, skillimportClick("掃描")),
		skillimportScene("sync-pending", none, held("POST", "skills/git/sync"), syncDialog, skillimportClick("掃描", "確認")),
		skillimportScene("install", none, nil, install),
		skillimportScene("install-results", none, nil, install, skillimportClick("安裝")),
	)
}
