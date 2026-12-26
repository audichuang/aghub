package settings_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// fake is the desktop, recording what the page asks of it.
type fake struct {
	theme, language    string
	opened, revealed   []string
	autostart, windows bool
	autostartError     error
	logDir, save       string
	logHold            chan struct{} // when set, reading the logs waits for it

	// The update check and the scheduled check. mu guards what the calls made
	// off the UI thread touch.
	mu                            sync.Mutex
	canUpdate                     bool
	offered                       string // the version CheckUpdate answers
	updateErr, installErr         error
	hold                          chan struct{} // when set, the update calls wait for it
	schedule                      settings.Schedule
	scheduleErr, setErr, checkErr error // checkErr is ResolveCLI's
	calls                         []string
}

func (f *fake) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fake) made() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// set changes the fake while the window may be calling it.
func (f *fake) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fake) CanUpdate() bool { return f.canUpdate }
func (f *fake) Restart()        { f.record("restart") }

func (f *fake) CheckUpdate() (string, error) {
	f.record("check")
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.offered, f.updateErr
}

func (f *fake) InstallUpdate(progress func(int)) error {
	f.record("install")
	progress(40)
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.installErr
}

func (f *fake) Schedule() (settings.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.schedule, f.scheduleErr
}

func (f *fake) ResolveCLI(path string) (string, error) {
	f.record("resolve " + path)
	f.mu.Lock()
	defer f.mu.Unlock()
	return path, f.checkErr
}

func (f *fake) SetSchedule(on bool, cli string) (settings.Schedule, error) {
	f.record(fmt.Sprintf("schedule %t %s", on, cli))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return settings.Schedule{}, f.setErr
	}
	f.schedule.Enabled = on
	return f.schedule, nil
}

func (f *fake) Name() string                    { return "aghub" }
func (f *fake) Version() string                 { return "9.9.9" }
func (f *fake) ApplyTheme(theme string)         { f.theme = theme }
func (f *fake) ApplyLanguage(tag string)        { f.language = tag }
func (f *fake) Autostart() (bool, bool)         { return f.autostart, f.windows }
func (f *fake) SavePath(string) (string, error) { return f.save, nil }
func (f *fake) Reveal(path string)              { f.revealed = append(f.revealed, path) }
func (f *fake) OpenURL(url string) error        { f.opened = append(f.opened, url); return nil }
func (f *fake) Picture(string) func() ui.ImageSource {
	return func() ui.ImageSource { return nil }
}

func (f *fake) LogDir() (string, error) {
	f.mu.Lock()
	hold := f.logHold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return f.logDir, nil
}

func (f *fake) SetAutostart(on bool) error {
	if f.autostartError == nil {
		f.autostart = on
	}
	return f.autostartError
}

// wire records the requests after the page has loaded, and fails or holds
// those a test says to.
type wire struct {
	mu    sync.Mutex
	sent  []string
	fail  string        // "METHOD path" answered 409
	hold  string        // "METHOD path" kept until release
	ready chan struct{} // closed by release
}

func (w *wire) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		body = " " + string(b)
		r.Body = io.NopCloser(strings.NewReader(string(b)))
	}
	route := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/")
	w.mu.Lock()
	w.sent = append(w.sent, route+body)
	fail, hold, ready := w.fail, w.hold, w.ready
	w.mu.Unlock()
	if hold == route {
		<-ready
	}
	if fail == route {
		return &http.Response{
			StatusCode: http.StatusConflict, Request: r, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":"refused by the test","code":"X"}`)),
		}, nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (w *wire) requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.sent)
}

type session struct {
	pagetest.Page
	t    *testing.T
	host *fake
	wire *wire
}

func open(t *testing.T, tab string, o stub.Options, host *fake, prepare func(*store.Store) error) session {
	t.Helper()
	if host == nil {
		host = &fake{logDir: t.TempDir()}
	}
	p := pagetest.Open(t, "/settings?tab="+tab, settings.With(host), o, prepare)
	w := &wire{ready: make(chan struct{})}
	p.Env.API.HTTP.Transport = w
	return session{p, t, host, w}
}

func (s session) click(name string) {
	s.t.Helper()
	if err := s.Click(name); err != nil {
		s.t.Fatal(err)
	}
	s.Advance(100 * time.Millisecond)
}

// named clicks the control of a role, where a text of the same words shows too.
func (s session) named(role ui.AccessRole, name string) {
	s.t.Helper()
	all := s.AccessAll()
	// The last: what a dialog shows comes after the page under it.
	for i := len(all) - 1; i >= 0; i-- {
		if a := all[i]; a.Role == role && a.Name == name {
			s.ClickAt(a.Bounds.Center())
			s.Advance(100 * time.Millisecond)
			return
		}
	}
	s.t.Fatalf("no %v named %q in %+v", role, name, all)
}

// switched reports the switch of this name, which a heading of the same words
// hides from Checked.
func (s session) switched(name string) bool {
	return slices.ContainsFunc(s.AccessAll(), func(a ui.AccessInfo) bool {
		return a.Role == ui.RoleSwitch && a.Name == name && a.Checked
	})
}

func (s session) fill(field, text string) {
	s.t.Helper()
	s.named(ui.RoleTextField, field)
	s.Type(text)
}

// until advances the window until ok, which what runs off the UI thread needs.
func (s session) until(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		s.Advance(50 * time.Millisecond)
		if ok() {
			return
		}
	}
	s.t.Fatalf("never %s: %q sent %q", what, s.Texts(), s.wire.requests())
}

func (s session) shows(texts ...string) {
	s.t.Helper()
	for _, text := range texts {
		s.until("showed "+text, func() bool { return s.HasText(text) })
	}
}

func (s session) sent(request string) {
	s.t.Helper()
	s.until("sent "+request, func() bool { return slices.Contains(s.wire.requests(), request) })
}

func TestOpeningChangesNoPreference(t *testing.T) {
	s := open(t, "appearance", stub.Options{}, nil, nil)
	s.shows("佈景主題")
	theme, _ := s.Env.Store.Theme()
	language, _ := s.Env.Store.Language()
	if theme != "" || language != "" || s.host.theme != "" || s.host.language != "" {
		t.Errorf("stored %q %q, applied %q %q", theme, language, s.host.theme, s.host.language)
	}
}

func TestThemeAndLanguageApplyAtOnce(t *testing.T) {
	s := open(t, "appearance", stub.Options{}, nil, nil)
	s.shows("佈景主題", "側邊欄")
	s.click("深色")
	if theme, _ := s.Env.Store.Theme(); theme != "dark" || s.host.theme != "dark" {
		t.Errorf("theme: stored %q, applied %q", theme, s.host.theme)
	}
	s.click("繁體中文")
	s.click("English")
	s.until("applied English", func() bool { return s.host.language == "en" })
	if language, _ := s.Env.Store.Language(); language != "en" {
		t.Errorf("stored %q", language)
	}
	// What the window does once the app's language changes.
	s.SetLocale("en")
	t.Cleanup(func() { s.SetLocale("") })
	s.shows("Select your preferred language", "Appearance", "Reset Sidebar")
	if s.HasText("佈景主題") {
		t.Errorf("Chinese left: %q", s.Texts())
	}
}

func TestTabFollowsTheAddress(t *testing.T) {
	s := open(t, "application", stub.Options{}, nil, nil)
	s.shows("9.9.9", "團隊")
	s.click("整合")
	if at := s.Env.Router.Location(); at != "/settings?tab=integrations" {
		t.Errorf("at %q", at)
	}
	s.shows("程式碼編輯器")
	s.Env.Go("/settings?tab=logs")
	s.Env.Changed()
	s.shows("診斷日誌")
}

func TestSidebarChoicesAreSaved(t *testing.T) {
	s := open(t, "appearance", stub.Options{}, nil, nil)
	items := func() []logic.SidebarItem {
		got, err := s.Env.Store.SidebarItems()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := items()[0].ID
	name := s.Env.T.T("mcpServers")
	s.click(name)
	if i := slices.IndexFunc(items(), func(i logic.SidebarItem) bool { return i.ID == "mcp" }); items()[i].Visible {
		t.Errorf("mcp still shown: %v", items())
	}
	s.click("將 " + name + " 下移")
	if items()[0].ID == first && first == "mcp" {
		t.Errorf("mcp did not move: %v", items())
	}
	s.click("重設側邊欄")
	if want := logic.DefaultSidebarItems(); !slices.Equal(items(), want) {
		t.Errorf("after reset %v, want %v", items(), want)
	}
}

func TestSidebarThatCannotBeReadCannotBeChanged(t *testing.T) {
	s := open(t, "appearance", stub.Options{}, nil, func(p *store.Store) error { return p.Set("sidebarItems", 42) })
	s.shows(s.Env.T.T("sidebarLoadError"))
	if s.HasText("重設側邊欄") {
		t.Errorf("the controls show: %q", s.Texts())
	}
}

func TestAgentSwitchSendsTheSelection(t *testing.T) {
	s := open(t, "agents", stub.Options{}, nil, nil)
	s.shows("Claude Code", "透過 全域設定 / 命令列工具 偵測到")
	if s.HasText("Cursor") {
		t.Errorf("an agent nothing was detected for shows: %q", s.Texts())
	}
	if !s.Checked("切換 Codex") || s.Checked("切換 Windsurf") {
		t.Fatal("the switches do not follow the selection")
	}
	s.click("切換 Codex")
	s.sent(`PUT agents/disabled {"agents":["windsurf","codex"]}`)
}

func TestAgentSwitchGoesBackWhenRefused(t *testing.T) {
	s := open(t, "agents", stub.Options{}, nil, nil)
	s.wire.fail = "PUT agents/disabled"
	s.click("切換 Codex")
	s.shows("refused by the test")
	s.until("switched back on", func() bool { return s.Checked("切換 Codex") })
}

// While a switch is being saved it shows what is saved, and takes no other
// press: React's is bound to the server's answer.
func TestAgentSwitchWaitsForTheServer(t *testing.T) {
	s := open(t, "agents", stub.Options{}, nil, nil)
	const route = `PUT agents/disabled {"agents":["windsurf","codex"]}`
	s.wire.hold = "PUT agents/disabled"
	s.click("切換 Codex")
	s.sent(route)
	codex := s.control("切換 Codex", ui.RoleSwitch)
	if !codex.Checked || !codex.Disabled {
		t.Errorf("while saving: checked %v, disabled %v", codex.Checked, codex.Disabled)
	}
	_ = s.Click("切換 Codex")
	s.Advance(100 * time.Millisecond)
	close(s.wire.ready)
	s.until("off", func() bool { return !s.Checked("切換 Codex") })
	if n := len(slices.DeleteFunc(s.wire.requests(), func(r string) bool { return !strings.HasPrefix(r, "PUT") })); n != 1 {
		t.Errorf("%d writes: %q", n, s.wire.requests())
	}
}

// An agent roster that cannot be read is not one with no agents, which is what
// React shows.
func TestAgentsThatCannotBeReadSayWhy(t *testing.T) {
	s := open(t, "agents", stub.Options{Broken: "agents/availability"}, nil, nil)
	s.shows("status code 500", "重試")
	if s.HasText("沒有可用的代理") || s.HasText("Claude Code") {
		t.Errorf("a failure reads as an answer: %q", s.Texts())
	}
	s.Stub.Set(stub.Options{})
	s.click("重試")
	s.shows("Claude Code")
}

func TestAgentSearchAndFilter(t *testing.T) {
	s := open(t, "agents", stub.Options{}, nil, nil)
	if err := s.Focus(s.Env.T.T("searchAgents")); err != nil {
		t.Fatal(err)
	}
	s.Type("zzz")
	s.shows("沒有符合的代理", "請嘗試調整搜尋或篩選條件。")
	s.Key(0, ui.KeyEscape)
	s.click("已停用")
	s.shows("Windsurf")
	if s.HasText("Claude Code") {
		t.Errorf("an enabled agent passes the filter: %q", s.Texts())
	}
}

func TestNoDetectedAgents(t *testing.T) {
	s := open(t, "agents", stub.Options{Undetected: true}, nil, nil)
	s.shows("沒有可用的代理")
}

func TestDeleteCredential(t *testing.T) {
	s := open(t, "integrations", stub.Options{}, nil, nil)
	s.shows("personal", "GitHub")
	const id = "8f2f6f6e-0c1b-4c55-9d5e-2a6f0f5b1a01"
	s.click("刪除憑證 personal")
	s.shows("確定要刪除此憑證嗎？此操作無法復原。")

	s.wire.fail = "DELETE credentials/" + id
	s.click("刪除")
	s.shows("refused by the test", "確定要刪除此憑證嗎？此操作無法復原。")

	s.wire.fail = ""
	s.click("刪除")
	s.shows("憑證已刪除")
	s.sent("GET credentials")
	s.until("closed", func() bool { return !s.HasText("確定要刪除此憑證嗎") })
}

func TestCreateCredential(t *testing.T) {
	s := open(t, "integrations", stub.Options{}, nil, nil)
	s.click("新增憑證")
	s.click("建立")
	s.shows("請輸入憑證名稱。", "請輸入 GitHub 權杖。")
	s.click("在 GitHub 生成 →")
	if len(s.host.opened) != 1 || !strings.Contains(s.host.opened[0], "scopes=repo,read:org") {
		t.Errorf("opened %q", s.host.opened)
	}
	s.fill("名稱", "  work ")
	s.fill("權杖", " ghp_secret ")
	if len(s.wire.requests()) != 0 {
		t.Fatalf("sent before the form was complete: %q", s.wire.requests())
	}

	s.wire.fail = "POST credentials"
	s.click("建立")
	s.shows("refused by the test")
	s.sent(`POST credentials {"name":"work","token":"ghp_secret"}`)

	// What was typed is still there.
	s.wire.fail = ""
	s.click("建立")
	s.shows("憑證新增成功")
	s.sent("GET credentials")
	if got := s.wire.requests(); len(slices.DeleteFunc(got, func(r string) bool {
		return r != `POST credentials {"name":"work","token":"ghp_secret"}`
	})) != 2 {
		t.Errorf("sent %q", s.wire.requests())
	}
}

func TestPendingCreateCannotBeSentTwice(t *testing.T) {
	s := open(t, "integrations", stub.Options{}, nil, nil)
	s.wire.hold = "POST credentials"
	s.click("新增憑證")
	s.fill("名稱", "work")
	s.fill("權杖", "t")
	s.click("建立")
	s.until("posted", func() bool { return len(s.wire.requests()) > 0 })
	s.Key(0, ui.KeyEnter)
	_ = s.Click("建立")
	s.Advance(200 * time.Millisecond)
	posts := 0
	for _, r := range s.wire.requests() {
		if strings.HasPrefix(r, "POST") {
			posts++
		}
	}
	if posts != 1 {
		t.Errorf("%d posts: %q", posts, s.wire.requests())
	}
	close(s.wire.ready)
	s.shows("憑證新增成功")
}

func TestCredentialsThatCannotBeReadSayWhy(t *testing.T) {
	s := open(t, "integrations", stub.Options{Broken: "credentials"}, nil, nil)
	s.shows("status code 500", "重試", "VS Code")
	if s.HasText("尚無憑證") {
		t.Errorf("a failure reads as empty: %q", s.Texts())
	}
	s.Stub.Set(stub.Options{})
	s.click("重試")
	s.shows("personal")
}

func TestNoCredentials(t *testing.T) {
	s := open(t, "integrations", stub.Options{Empty: true}, nil, nil)
	s.shows("尚無憑證，點擊新增以開始使用。")
}

func TestCodeEditorIsSaved(t *testing.T) {
	s := open(t, "integrations", stub.Options{}, nil, nil)
	s.shows("VS Code")
	s.click("VS Code")
	if s.HasText("Windsurf") {
		t.Errorf("an editor not installed is offered: %q", s.Texts())
	}
	s.click("Cursor")
	s.until("saved", func() bool {
		p, err := s.Env.Store.IntegrationPreferences()
		return err == nil && p.CodeEditor == "cursor"
	})
}

// React offers an empty menu under HeroUI's untranslated "Select an item".
func TestNoEditorsShowsAPlaceholder(t *testing.T) {
	s := open(t, "integrations", stub.Options{Empty: true}, nil, nil)
	s.shows("不可用")
	if s.HasText("Select an item") || !slices.ContainsFunc(s.AccessAll(), func(a ui.AccessInfo) bool {
		return a.Name == "程式碼編輯器" && a.Disabled
	}) {
		t.Errorf("a menu with nothing to choose can be opened: %+v", s.AccessAll())
	}
}

// React draws nothing under the table's header while they are read, which
// looks like a table with no rows.
func TestCredentialsBeingReadSpin(t *testing.T) {
	recorded := stub.New(stub.Options{})
	held := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/credentials" {
			<-r.Context().Done()
			return
		}
		recorded.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		held.CloseClientConnections()
		held.Close()
	})
	upstream, err := url.Parse(held.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The delay only keeps Open from waiting for what never answers.
	s := open(t, "integrations", stub.Options{Upstream: upstream, Delay: time.Nanosecond}, nil, nil)
	s.shows("名稱", "Loading")
	if s.HasText("尚無憑證") {
		t.Errorf("reading shows as none: %q", s.Texts())
	}
}

func TestDeleteCanBeDismissedWhilePending(t *testing.T) {
	s := open(t, "integrations", stub.Options{}, nil, nil)
	const route = "DELETE credentials/8f2f6f6e-0c1b-4c55-9d5e-2a6f0f5b1a01"
	s.wire.hold = route
	s.click("刪除憑證 personal")
	s.click("刪除")
	s.sent(route)
	s.shows("刪除中...")
	_ = s.Click("刪除中...")
	s.click("取消")
	s.until("closed", func() bool { return !s.HasText("確定要刪除此憑證嗎") })
	close(s.wire.ready)
	s.shows("憑證已刪除")
	if n := len(slices.DeleteFunc(s.wire.requests(), func(r string) bool { return r != route })); n != 1 {
		t.Errorf("%d deletes: %q", n, s.wire.requests())
	}
}

func TestUpdateIsCheckedDownloadedAndRestarted(t *testing.T) {
	host := &fake{canUpdate: true, offered: "3.0.0", hold: make(chan struct{})}
	s := open(t, "application", stub.Options{}, host, nil)
	s.shows("點擊檢查更新")
	s.click("檢查更新")
	s.shows("正在檢查更新...")
	host.hold <- struct{}{}
	s.shows("有新版本 3.0.0 可用")
	s.click("下載並安裝")
	s.shows("正在下載更新... 40%")

	// Leaving the page neither loses the download nor allows a second.
	s.click("外觀")
	s.shows("佈景主題")
	s.click("關於")
	s.shows("正在下載更新... 40%")
	_ = s.Click("重新檢查")
	s.Advance(100 * time.Millisecond)

	host.hold <- struct{}{}
	s.shows("更新已安裝 —— 重新啟動即完成", "更新已安裝成功")
	s.named(ui.RoleButton, "立即重新啟動")
	if want := []string{"check", "install", "restart"}; !slices.Equal(host.made(), want) {
		t.Errorf("made %q", host.made())
	}
}

func TestUpdateFailuresSayWhyAndCanBeRetried(t *testing.T) {
	host := &fake{canUpdate: true, updateErr: errors.New("no network")}
	s := open(t, "application", stub.Options{}, host, nil)
	s.click("檢查更新")
	s.shows("更新錯誤: no network")
	host.set(func() { host.updateErr, host.offered, host.installErr = nil, "3.0.0", errors.New("bad signature") })
	s.click("重新檢查")
	// The check answers on another goroutine: pressed at once, 31 of 120 failed
	// with 24 running side by side.
	s.shows("下載並安裝")
	s.click("下載並安裝")
	s.shows("更新錯誤: bad signature")
	host.set(func() { host.offered = "" })
	s.click("重新檢查")
	s.shows("目前沒有更新")
}

func TestScheduleIsSwitched(t *testing.T) {
	host := &fake{schedule: settings.Schedule{
		CLIPath: "/bin/aghub-cli",
		Last:    logic.LastSkillCheck{UpdateAvailable: 2, Failed: 1, NeedsAuth: 3, FinishedAt: "2026-12-20T09:00:00Z"},
	}}
	s := open(t, "application", stub.Options{}, host, nil)
	s.shows("上次檢查：2 個可更新，1 個失敗（2026-12-20T09:00:00Z）", "3 個私有來源被略過")
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	s.shows("已啟用定期 skill 檢查")
	s.until("on", func() bool { return s.switched("定期檢查 skill 更新") })
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	s.shows("已關閉定期 skill 檢查")
	// The toast comes before the schedule is read again, and a press on the
	// stale switch asks to turn it off once more.
	s.until("off", func() bool { return !s.switched("定期檢查 skill 更新") })

	host.set(func() { host.setErr = errors.New("systemctl failed") })
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	s.shows("systemctl failed")
	s.until("back off", func() bool { return !s.switched("定期檢查 skill 更新") })
	want := []string{"schedule true /bin/aghub-cli", "schedule false /bin/aghub-cli", "schedule true /bin/aghub-cli"}
	if !slices.Equal(host.made(), want) {
		t.Errorf("made %q", host.made())
	}
}

func TestScheduleTakesACLIPath(t *testing.T) {
	host := &fake{checkErr: errors.New("aghub-cli not found at /x")}
	s := open(t, "application", stub.Options{}, host, nil)
	s.shows("需要安裝 aghub-cli（或把它加進 PATH）才能啟用定期檢查。", "尚未跑過背景檢查。")
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	s.fill("aghub-cli 路徑", "/x")
	s.click("使用這個路徑")
	s.shows("aghub-cli not found at /x")
	if kept, _ := s.Env.Store.AghubCLIPath(); kept != "" {
		t.Errorf("kept %q", kept)
	}
	// What was typed stays, so it is sent again.
	host.set(func() { host.checkErr = nil })
	s.click("使用這個路徑")
	s.shows("已存下 aghub-cli 路徑", "每天 09:00")
	if kept, _ := s.Env.Store.AghubCLIPath(); kept != "/x" {
		t.Errorf("kept %q", kept)
	}
	if want := []string{"resolve /x", "resolve /x"}; !slices.Equal(host.made(), want) {
		t.Errorf("made %q", host.made())
	}
}

func TestSchedulePathIsRegisteredBeforeItIsKept(t *testing.T) {
	host := &fake{schedule: settings.Schedule{Enabled: true}, setErr: errors.New("launchctl failed")}
	s := open(t, "application", stub.Options{}, host, nil)
	s.fill("aghub-cli 路徑", "/x")
	s.click("使用這個路徑")
	s.shows("launchctl failed")
	if kept, _ := s.Env.Store.AghubCLIPath(); kept != "" {
		t.Errorf("kept %q", kept)
	}
	if want := []string{"resolve /x", "schedule true /x"}; !slices.Equal(host.made(), want) {
		t.Errorf("made %q", host.made())
	}
}

func TestScheduleThatCannotBeReadSaysWhy(t *testing.T) {
	host := &fake{scheduleErr: errors.New("schtasks is stuck"), schedule: settings.Schedule{CLIPath: "/bin/aghub-cli"}}
	s := open(t, "application", stub.Options{}, host, nil)
	s.shows("schtasks is stuck")
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	if len(host.made()) != 0 {
		t.Errorf("an unread schedule was switched: %q", host.made())
	}
	host.set(func() { host.scheduleErr = nil })
	s.click("重試")
	s.until("read", func() bool { return !s.HasText("schtasks is stuck") })
}

func TestUnavailableControlsAskNothing(t *testing.T) {
	host := &fake{schedule: settings.Schedule{Unavailable: true}}
	s := open(t, "application", stub.Options{}, host, nil)
	s.shows("不可用", "使用這個路徑")
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	for _, name := range []string{"檢查更新", "使用這個路徑"} {
		_ = s.Click(name)
		s.Advance(100 * time.Millisecond)
	}
	if len(host.made()) != 0 {
		t.Errorf("made %q", host.made())
	}
}

func TestScheduleRepairForgetsAPathThatIsGone(t *testing.T) {
	host := &fake{schedule: settings.Schedule{Enabled: true, Gone: "/old/aghub-cli", CLIPath: "/new/aghub-cli"}}
	s := open(t, "application", stub.Options{}, host, func(p *store.Store) error { return p.SetAghubCLIPath("/old/aghub-cli") })
	s.named(ui.RoleSwitch, "定期檢查 skill 更新")
	s.shows("已啟用定期 skill 檢查")
	if kept, _ := s.Env.Store.AghubCLIPath(); kept != "" {
		t.Errorf("kept %q", kept)
	}
}

func TestScheduleSaysWhatDoesNotRun(t *testing.T) {
	const name = "定期檢查 skill 更新"
	for _, c := range []struct {
		what     string
		schedule settings.Schedule
		says     string
		on       bool
		press    string
	}{
		{"no aghub-cli", settings.Schedule{}, "github.com/audichuang/aghub/releases", false, ""},
		{"an old registration without one", settings.Schedule{Enabled: true}, "github.com/audichuang/aghub/releases", true, "schedule false "},
		{"gone, to repair", settings.Schedule{Enabled: true, Gone: "/old/aghub-cli", CLIPath: "/new/aghub-cli"}, "打開開關即可修復", false, "schedule true /new/aghub-cli"},
		{"gone, to remove", settings.Schedule{Enabled: true, Gone: "/old/aghub-cli"}, "或關閉開關移除排程", true, "schedule false "},
		{"a failed run", settings.Schedule{Enabled: true, CLIPath: "/bin/aghub-cli", LastExit: 2}, "上次排程執行失敗（結束碼 2）", true, ""},
		{"an unreadable result", settings.Schedule{CLIPath: "/bin/aghub-cli", Unread: "unexpected EOF"}, "讀不到上次執行的結果：unexpected EOF", false, ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			host := &fake{schedule: c.schedule}
			s := open(t, "application", stub.Options{}, host, nil)
			s.shows(c.says)
			if got := s.switched(name); got != c.on {
				t.Errorf("switched %t", got)
			}
			if c.press == "" {
				return
			}
			s.named(ui.RoleSwitch, name)
			s.until("asked", func() bool { return len(host.made()) > 0 })
			if got := host.made(); !slices.Equal(got, []string{c.press}) {
				t.Errorf("made %q", got)
			}
		})
	}
}

func TestEditorsThatCannotBeReadSayWhy(t *testing.T) {
	s := open(t, "integrations", stub.Options{Broken: "integrations/code-editors"}, nil, nil)
	s.shows("讀不到已安裝的編輯器。", "personal")
}

const logText = "2026-12-01T10:00:00.5+08:00 INFO [aghub] started\n" +
	"2026-12-01T10:00:02+08:00 ERROR [aghub] the sync broke\n" +
	"not a log line at all\n"

func logs(t *testing.T) *fake {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"aghub.log":                     logText,
		"aghub_2026-11-30_00-00-00.log": "2026-11-30T09:00:00Z WARN [aghub] old warning\n",
		"store.json":                    "{}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &fake{logDir: dir, save: filepath.Join(t.TempDir(), "out.zip")}
}

func TestLogsSearchAndFilter(t *testing.T) {
	s := open(t, "logs", stub.Options{}, logs(t), nil)
	s.shows("4 條", "2 個檔案", "the sync broke", "old warning", "顯示 3 / 3 條", "2026-12-01 10:00:02+08:")
	if err := s.Focus(s.Env.T.T("searchLogs")); err != nil {
		t.Fatal(err)
	}
	s.Type("sync")
	s.shows("顯示 1 / 1 條")
	if s.HasText("old warning") {
		t.Errorf("the search did not filter: %q", s.Texts())
	}
	s.Key(0, ui.KeyEscape)
	s.shows("old warning")
	s.click("日誌級別")
	s.click("WARN")
	s.shows("顯示 1 / 1 條", "old warning")
	s.click("開啟資料夾")
	if !slices.Equal(s.host.revealed, []string{s.host.logDir}) {
		t.Errorf("revealed %q", s.host.revealed)
	}
}

func TestLogsExport(t *testing.T) {
	host := logs(t)
	s := open(t, "logs", stub.Options{}, host, nil)
	s.shows("顯示 3 / 3 條")
	s.click("匯出日誌")
	s.shows("日誌匯出成功", "out.zip")
	z, err := zip.OpenReader(host.save)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	if want := []string{"logs/aghub.log", "logs/aghub_2026-11-30_00-00-00.log", "manifest.json"}; !slices.Equal(names, want) {
		t.Errorf("zip holds %q", names)
	}
	if !slices.Equal(host.revealed, []string{host.save}) {
		t.Errorf("revealed %q", host.revealed)
	}
}

func TestLogsExportFailureIsSaid(t *testing.T) {
	host := logs(t)
	host.save = filepath.Join(host.logDir, "missing", "out.zip")
	s := open(t, "logs", stub.Options{}, host, nil)
	s.shows("顯示 3 / 3 條")
	s.click("匯出日誌")
	s.shows("日誌匯出失敗: failed to create zip")
}

func TestLogsClear(t *testing.T) {
	host := logs(t)
	s := open(t, "logs", stub.Options{}, host, nil)
	s.shows("顯示 3 / 3 條")
	s.click("清除日誌")
	s.shows("將刪除所有日誌檔案。此操作無法復原。")
	s.named(ui.RoleButton, "清除日誌")
	s.shows("已清除 2 個日誌檔案", "沒有找到日誌條目", "1 個檔案")
	if b, err := os.ReadFile(filepath.Join(host.logDir, "aghub.log")); err != nil || len(b) != 0 {
		t.Errorf("aghub.log: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(host.logDir, "aghub_2026-11-30_00-00-00.log")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the archive is left: %v", err)
	}
}

func TestLogsClearedOnlyPartlySaySo(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that refuses a removal")
	}
	host := logs(t)
	// aghub.log, the first, is still emptied; the archive cannot be removed.
	if err := os.Chmod(host.logDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(host.logDir, 0o755) })
	s := open(t, "logs", stub.Options{}, host, nil)
	s.shows("顯示 3 / 3 條")
	s.click("清除日誌")
	s.named(ui.RoleButton, "清除日誌")
	// The dialog stays for another try, over what is left of the list.
	s.shows("1 log file cleared before failure", "將刪除所有日誌檔案。此操作無法復原。", "顯示 1 / 1 條", "1 條 · ")
}

func TestLogsThatCannotBeReadSayWhy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "later")
	s := open(t, "logs", stub.Options{}, &fake{logDir: dir}, nil)
	s.shows("無法讀取日誌統計資料: failed to read log directory", "日誌載入失敗: failed to read log directory")
	if s.HasText("沒有找到日誌條目") {
		t.Errorf("a failure reads as empty: %q", s.Texts())
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s.click("重新整理")
	s.shows("沒有找到日誌條目")
}

// control is the last button, or element of the role given, of this name.
func (s session) control(name string, role ...ui.AccessRole) ui.AccessInfo {
	s.t.Helper()
	want := ui.RoleButton
	if len(role) > 0 {
		want = role[0]
	}
	all := s.AccessAll()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Role == want && all[i].Name == name {
			return all[i]
		}
	}
	s.t.Fatalf("no button %q", name)
	return ui.AccessInfo{}
}

// turns reports that what the button draws changes with time alone.
func (s session) turns(name string) bool {
	s.t.Helper()
	b := s.control(name).Bounds
	at := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
	first := image.NewRGBA(at)
	draw.Draw(first, at, s.Image(), at.Min, draw.Src)
	s.Advance(130 * time.Millisecond)
	second := image.NewRGBA(at)
	draw.Draw(second, at, s.Image(), at.Min, draw.Src)
	return !bytes.Equal(first.Pix, second.Pix)
}

func TestLogsShowThatTheyAreBeingRead(t *testing.T) {
	host := logs(t)
	s := open(t, "logs", stub.Options{}, host, nil)
	s.shows("顯示 3 / 3 條")
	s.MoveTo(ui.Point{X: 600, Y: 20})
	s.Advance(time.Second)
	if s.turns("重新整理") {
		t.Error("the refresh icon turns with nothing being read")
	}

	// A refresh that fails keeps what was read, under both errors.
	if err := os.Rename(host.logDir, host.logDir+"-away"); err != nil {
		t.Fatal(err)
	}
	s.click("重新整理")
	s.shows("無法讀取日誌統計資料: failed to read log directory", "日誌載入失敗: failed to read log directory")
	retries := func(disabled bool) func() bool {
		return func() bool {
			n := 0
			for _, a := range s.AccessAll() {
				if a.Role == ui.RoleButton && a.Name == "重試" && a.Disabled == disabled {
					n++
				}
			}
			return n == 2
		}
	}
	s.until("offered both retries", retries(false))

	hold := make(chan struct{})
	host.set(func() { host.logHold = hold })
	s.click("重新整理")
	s.until("held both retries back", retries(true))
	if !s.turns("重新整理") {
		t.Error("the refresh icon stands still while the logs are read")
	}
	if err := os.Rename(host.logDir+"-away", host.logDir); err != nil {
		t.Fatal(err)
	}
	close(hold)
	s.shows("顯示 3 / 3 條")
	s.MoveTo(ui.Point{X: 600, Y: 20})
	// The counts are read apart from the entries, and may come later.
	s.until("stopped the refresh icon", func() bool { return !s.turns("重新整理") })
}

// React's Card.Content keeps 4 between the filters and what is under them.
func TestLogsStandOffTheFilters(t *testing.T) {
	s := open(t, "logs", stub.Options{}, nil, nil)
	s.shows("沒有找到日誌條目")
	var field, empty ui.Rect
	for _, a := range s.AccessAll() {
		switch {
		case a.Role == ui.RoleTextField:
			field = a.Bounds
		case a.Name == "沒有找到日誌條目":
			empty = a.Bounds
		}
	}
	// 8 left of the field's group, 12 of padding, the line, 4, and 48 of room.
	if got := empty.Y - (field.Y + field.H); got != 73 {
		t.Errorf("the text is %v under the search field, want 73", got)
	}
}

func TestLogRotationSettings(t *testing.T) {
	s := open(t, "logs", stub.Options{}, nil, nil)
	s.click("日誌輪轉")
	field := s.Env.T.T("maxFileSizeMb")
	retype := func(text string) {
		s.named(ui.RoleTextField, field)
		s.Key(0, ui.KeyEnd)
		for range 10 {
			s.Key(0, ui.KeyBackspace)
		}
		s.Type(text)
	}
	for _, text := range []string{"0", "4294967296"} {
		retype(text)
		s.shows("1 – 4294967295")
		s.click("儲存")
		if c, _ := s.Env.Store.LogConfig(); c.MaxFileSizeMB != 10 {
			t.Errorf("%s was saved: %+v", text, c)
		}
	}
	// Over the arrows' 100, which React takes when typed.
	retype("500")
	s.shows("更改將在重啟應用程式後生效。")
	s.click("儲存")
	s.shows("日誌設定已儲存")
	if c, err := s.Env.Store.LogConfig(); err != nil || c.MaxFileSizeMB != 500 || c.MaxArchives != 5 {
		t.Errorf("saved %+v %v", c, err)
	}
}

// Where a browser lays the columns out: in proportion to their titles while
// there are no rows, else fitted to them.
func TestCredentialColumns(t *testing.T) {
	for _, c := range []struct {
		name string
		o    stub.Options
		wide bool
	}{
		{"empty", stub.Options{Empty: true}, true},
		{"failed", stub.Options{Broken: "credentials"}, true},
		{"rows", stub.Options{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := open(t, "integrations", c.o, nil, nil)
			s.until("laid out", func() bool {
				widths := map[string]float32{}
				for _, a := range s.AccessAll() {
					if a.Role == ui.RoleColumnHeader {
						widths[a.Name] = a.Bounds.W
					}
				}
				name, kind, rest := widths["名稱"], widths["類型"], widths[""]
				if c.wide {
					// The titles are as long as one another, the last has none.
					return name > 300 && name-kind < 2 && kind-name < 2 && rest > name/2 && rest < name*2/3
				}
				return kind == 76 && rest == 68
			})
		})
	}
}

func TestAutostart(t *testing.T) {
	host := &fake{windows: true, logDir: t.TempDir()}
	s := open(t, "application", stub.Options{}, host, nil)
	s.click("Windows 開機時啟動 aghub")
	if !host.autostart {
		t.Fatal("not asked for")
	}
	s.shows("已啟用開機自動啟動")
	host.autostartError = errors.New("registry says no")
	s.click("Windows 開機時啟動 aghub")
	s.shows("更新開機自動啟動失敗", "registry says no")
	if !s.Checked("Windows 開機時啟動 aghub") {
		t.Error("the switch shows what did not happen")
	}
}

func TestApplicationElsewhere(t *testing.T) {
	s := open(t, "application", stub.Options{}, nil, nil)
	if s.HasText("開機自動啟動") {
		t.Errorf("autostart shows off Windows: %q", s.Texts())
	}
	s.shows("不可用")
	s.click("AkaraChen")
	if !slices.Equal(s.host.opened, []string{"https://github.com/AkaraChen"}) {
		t.Errorf("opened %q", s.host.opened)
	}
}
