package main

import (
	"bytes"
	"embed"
	"errors"
	"image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Stand-ins for the team's avatars, which the React run is given too.
//
//go:embed avatars
var settingsAvatars embed.FS

// settingsPicture is the stand-in for the avatar of the GitHub user in url.
func settingsPicture(url string) ui.ImageSource {
	id, _, _ := strings.Cut(filepath.Base(url), "?")
	b, err := settingsAvatars.ReadFile("avatars/" + id + ".png")
	if err != nil {
		log.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		log.Fatal(err)
	}
	return ui.NewBitmap(img)
}

// settingsHost stands in for the desktop: no screenshot reads the real logs or
// fetches a picture.
type settingsHost struct {
	logDir  string
	windows bool

	// The update check: nothing is offered when noUpdater. offered and fail are
	// what it answers.
	noUpdater bool
	offered   string
	fail      error
	schedule  settings.Schedule
	// hang, once true, leaves the log folder unanswered: a clear that never ends.
	hang *atomic.Bool
	// checking and installing never end; unread is why the scheduled check
	// cannot be read.
	checking, installing bool
	unread               error
}

func (h settingsHost) CanUpdate() bool { return !h.noUpdater }
func (h settingsHost) CheckUpdate() (string, error) {
	if h.checking {
		select {}
	}
	return h.offered, h.fail
}
func (h settingsHost) InstallUpdate(progress func(int)) error {
	progress(40)
	if h.installing {
		select {}
	}
	return nil
}
func (settingsHost) Restart()                               {}
func (h settingsHost) Schedule() (settings.Schedule, error) { return h.schedule, h.unread }
func (settingsHost) ResolveCLI(path string) (string, error) { return path, nil }
func (h settingsHost) SetSchedule(bool, string) (settings.Schedule, error) {
	return h.schedule, nil
}

func (settingsHost) Name() string              { return "aghub" }
func (settingsHost) Version() string           { return "2.44.3" }
func (settingsHost) ApplyTheme(string)         {}
func (settingsHost) ApplyLanguage(string)      {}
func (h settingsHost) Autostart() (bool, bool) { return false, h.windows }
func (settingsHost) SetAutostart(bool) error   { return nil }
func (h settingsHost) LogDir() (string, error) {
	if h.hang != nil && h.hang.Load() {
		select {}
	}
	return h.logDir, nil
}
func (settingsHost) SavePath(string) (string, error) { return "", nil }
func (settingsHost) Reveal(string)                   {}
func (settingsHost) OpenURL(string) error            { return nil }
func (settingsHost) Picture(url string) func() ui.ImageSource {
	picture := settingsPicture(url)
	return func() ui.ImageSource { return picture }
}

// settingsUpstream answers with the recordings what handle does not take.
func settingsUpstream(handle func(*http.Request) http.HandlerFunc) *url.URL {
	recordings := stub.New(stub.Options{Page: "settings"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := handle(r); h != nil {
			h(w, r)
			return
		}
		recordings.ServeHTTP(w, r)
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		log.Fatal(err)
	}
	return u
}

// settingsClicks presses the controls of these names one after the other, the
// last of the buttons so named where a title says the same.
func settingsClicks(names ...string) func(*app.Model, *ui.Tester) error {
	return func(_ *app.Model, tt *ui.Tester) error {
		for _, name := range names {
			var at *ui.Rect
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton && a.Name == name {
					at = &a.Bounds
				}
			}
			if at != nil {
				tt.ClickAt(at.Center())
			} else if err := tt.Click(name); err != nil {
				return err
			}
			tt.Advance(200 * time.Millisecond)
			// What the click asked of the API answers off the UI thread.
			time.Sleep(100 * time.Millisecond)
		}
		// Where the React run parks the pointer, so that nothing is hovered.
		tt.MoveTo(ui.Point{X: 600, Y: 20})
		return nil
	}
}

func settingsFill(name, text string) func(*app.Model, *ui.Tester) error {
	return func(_ *app.Model, tt *ui.Tester) error {
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleTextField && a.Name == name {
				tt.ClickAt(a.Bounds.Center())
			}
		}
		tt.Type(text)
		return nil
	}
}

func settingsSteps(steps ...func(*app.Model, *ui.Tester) error) func(*app.Model, *ui.Tester) error {
	return func(m *app.Model, tt *ui.Tester) error {
		for _, step := range steps {
			if err := step(m, tt); err != nil {
				return err
			}
			tt.Advance(200 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		tt.MoveTo(ui.Point{X: 600, Y: 20})
		tt.Advance(time.Second)
		return nil
	}
}

// The lines the React run is given for the log viewer.
const settingsLog = `2026-12-20T09:00:00.120+08:00 INFO [aghub_api] api request started: GET /api/v1/agents
2026-12-20T09:00:01.004+08:00 WARN [aghub_core] skill lock is older than the store
2026-12-20T09:00:02.300+08:00 ERROR [aghub_api] 讀取技能來源失敗：a very long message that has to wrap onto a second line because the repository answered with an unusually detailed reason for refusing the request
2026-12-20T09:00:03.000+08:00 DEBUG [rocket::server] request finished
`

func init() {
	// A fixed place: the shots that name it come out the same every run.
	dir := filepath.Join(os.TempDir(), "aghub-uishots-settings-logs")
	full, none, part := filepath.Join(dir, "full"), filepath.Join(dir, "none"), filepath.Join(dir, "part")
	for _, d := range []string{full, none, part} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(full, "aghub.log"), []byte(settingsLog), 0o644); err != nil {
		log.Fatal(err)
	}
	host := settingsHost{logDir: full, schedule: settings.Schedule{CLIPath: "/usr/local/bin/aghub-cli"}}
	settings.Default = host
	on := func(h settingsHost, seed ...func(*store.Store) error) func(*store.Store) error {
		return func(s *store.Store) error {
			settings.Default = h
			for _, f := range seed {
				if err := f(s); err != nil {
					return err
				}
			}
			return nil
		}
	}
	add := func(name, tab string, sc scene) {
		sc.name, sc.at = "settings-"+name, "/settings?tab="+tab
		if sc.prefs == nil {
			sc.prefs = on(host)
		}
		scenes = append(scenes, sc)
	}
	never := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	conflict := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"Credential name already exists","code":"CREDENTIAL_NAME_EXISTS"}`))
	}
	writes := func(h http.HandlerFunc) *url.URL {
		return settingsUpstream(func(r *http.Request) http.HandlerFunc {
			if r.Method == http.MethodGet {
				return nil
			}
			return h
		})
	}
	// Only the page's own reads: the window waits for the agents.
	holding := func(route string) stub.Options {
		return stub.Options{Upstream: settingsUpstream(func(r *http.Request) http.HandlerFunc {
			if r.URL.Path != "/api/v1/"+route {
				return nil
			}
			return never
		})}
	}
	hang, refuse := writes(never), writes(conflict)

	add("appearance", "appearance", scene{})
	add("appearance-language", "appearance", scene{act: settingsClicks("繁體中文")})
	add("appearance-sidebar-error", "appearance", scene{
		prefs: on(host, func(s *store.Store) error { return s.Set("sidebarItems", 42) }),
	})

	add("agents", "agents", scene{})
	add("agents-disabled", "agents", scene{act: settingsClicks("已停用")})
	add("agents-none", "agents", scene{act: settingsFill("搜尋代理...", "zzz")})
	add("agents-empty", "agents", scene{stub: stub.Options{Empty: true}})
	// The window waits for the agents, so these two are of the whole of it.
	add("agents-loading", "agents", scene{stub: holding("agents/availability"), loading: true, gated: true})
	// The reads are tried again before they give up.
	add("agents-error", "agents", scene{stub: stub.Options{Broken: "agents/availability"}, act: settingsSteps(func(m *app.Model, tt *ui.Tester) error {
		return m.Settle(tt, nil)
	})})
	codex := settingsClicks("切換 Codex")
	add("agents-saving", "agents", scene{stub: stub.Options{Upstream: hang}, act: settingsSteps(codex)})
	broken := writes(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"stub failure","code":"INTERNAL"}`))
	})
	// The refusal has to arrive, or the shot is the one of saving.
	refused := func(m *app.Model, tt *ui.Tester) error {
		return m.Settle(tt, func() bool { return tt.HasText("stub failure") })
	}
	add("agents-save-failed", "agents", scene{stub: stub.Options{Upstream: broken}, act: settingsSteps(codex, refused)})

	add("integrations", "integrations", scene{})
	add("integrations-empty", "integrations", scene{stub: stub.Options{Empty: true}})
	add("integrations-loading", "integrations", scene{stub: holding("integrations/code-editors"), loading: true, act: settingsSteps()})
	add("integrations-credentials-loading", "integrations", scene{stub: holding("credentials"), loading: true, act: settingsSteps()})
	add("integrations-credentials-error", "integrations", scene{stub: stub.Options{Upstream: settingsUpstream(func(r *http.Request) http.HandlerFunc {
		if r.URL.Path != "/api/v1/credentials" {
			return nil
		}
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":"stub failure","code":"INTERNAL"}`))
		}
	})}, act: settingsSteps()})
	add("integrations-editors-error", "integrations", scene{stub: stub.Options{Broken: "integrations/code-editors"}, act: settingsSteps()})
	create := settingsClicks("新增憑證")
	filled := []func(*app.Model, *ui.Tester) error{create, settingsFill("名稱", "公司 work"), settingsFill("權杖", "ghp_secret"), settingsClicks("建立")}
	add("integrations-create", "integrations", scene{act: create})
	add("integrations-create-invalid", "integrations", scene{act: settingsClicks("新增憑證", "建立")})
	add("integrations-create-pending", "integrations", scene{stub: stub.Options{Upstream: hang}, act: settingsSteps(filled...)})
	add("integrations-create-failed", "integrations", scene{stub: stub.Options{Upstream: refuse}, act: settingsSteps(filled...)})
	remove := settingsClicks("刪除憑證 personal")
	add("integrations-delete", "integrations", scene{act: remove})
	add("integrations-delete-pending", "integrations", scene{stub: stub.Options{Upstream: hang}, act: settingsSteps(remove, settingsClicks("刪除"))})
	add("integrations-delete-failed", "integrations", scene{stub: stub.Options{Upstream: refuse}, act: settingsSteps(remove, settingsClicks("刪除"))})

	add("logs", "logs", scene{act: settingsSteps()})
	add("logs-empty", "logs", scene{prefs: on(settingsHost{logDir: none}), act: settingsSteps()})
	reading := host
	reading.hang = new(atomic.Bool)
	reading.hang.Store(true)
	add("logs-loading", "logs", scene{prefs: on(reading), loading: true, act: settingsSteps()})
	// The read is retried after a second.
	wait := func(*app.Model, *ui.Tester) error { time.Sleep(1500 * time.Millisecond); return nil }
	add("logs-error", "logs", scene{prefs: on(settingsHost{logDir: filepath.Join(dir, "missing")}), act: settingsSteps(wait)})
	add("logs-config", "logs", scene{act: settingsSteps(settingsClicks("日誌輪轉"))})
	add("logs-clear", "logs", scene{act: settingsSteps(settingsClicks("清除日誌"))})
	add("logs-config-invalid", "logs", scene{act: settingsSteps(settingsClicks("日誌輪轉"), settingsFill("最大檔案大小 (MB)", ""), func(_ *app.Model, tt *ui.Tester) error {
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type("0")
		return nil
	})})

	hanging := host
	hanging.hang = new(atomic.Bool)
	add("logs-clear-pending", "logs", scene{
		prefs: on(hanging, func(*store.Store) error { hanging.hang.Store(false); return nil }),
		act: settingsSteps(settingsClicks("清除日誌"), func(*app.Model, *ui.Tester) error {
			hanging.hang.Store(true)
			return nil
		}, settingsClicks("清除日誌")),
	})

	// A second file in a folder that lets none be removed: clearing empties the
	// first and fails at this one.
	partly := func(*store.Store) error {
		if err := os.Chmod(part, 0o755); err != nil {
			return err
		}
		for _, name := range []string{"aghub.log", "aghub_2026-11-30_00-00-00.log"} {
			if err := os.WriteFile(filepath.Join(part, name), []byte(settingsLog), 0o644); err != nil {
				return err
			}
		}
		return os.Chmod(part, 0o555)
	}
	add("logs-clear-partial", "logs", scene{
		prefs: on(settingsHost{logDir: part}, partly),
		act:   settingsSteps(settingsClicks("清除日誌", "清除日誌")),
	})

	add("application", "application", scene{})
	windows := host
	windows.windows = true
	add("application-windows", "application", scene{prefs: on(windows)})

	noCLI := host
	noCLI.schedule = settings.Schedule{}
	add("application-no-cli", "application", scene{prefs: on(noCLI)})
	offered, current, failed := host, host, host
	offered.offered = "3.0.0"
	failed.fail = errors.New("no network")
	check := settingsSteps(settingsClicks("檢查更新"))
	add("application-update-available", "application", scene{prefs: on(offered), act: check})
	add("application-update-current", "application", scene{prefs: on(current), act: check})
	add("application-update-error", "application", scene{prefs: on(failed), act: check})
	slow, downloading, unread := offered, offered, host
	slow.checking = true
	downloading.installing = true
	unread.unread = errors.New("schtasks is stuck")
	install := settingsSteps(settingsClicks("檢查更新"), settingsClicks("下載並安裝"))
	add("application-checking", "application", scene{prefs: on(slow), act: check})
	add("application-downloading", "application", scene{prefs: on(downloading), act: install})
	add("application-installed", "application", scene{prefs: on(offered), act: install})
	add("application-schedule-error", "application", scene{prefs: on(unread), act: settingsSteps()})
	// What a build with neither an updater nor a scheduler shows.
	unavailable := host
	unavailable.noUpdater, unavailable.schedule.Unavailable = true, true
	add("application-unavailable", "application", scene{prefs: on(unavailable)})
}
