package platform

import (
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go/server/servertest"
)

var logs = store.LogConfig{MaxFileSizeMB: 1, MaxArchives: 2}

// A fake desktop: nothing is shown or registered.
// The package links the server inside the app, so it may not write agent state
// into the real home.
func TestMain(m *testing.M) {
	check := servertest.Guard()
	os.Exit(check(apptest.Run(m)))
}

// fakeApp records what the package asks of the app and keeps its listeners.
type fakeApp struct {
	running, atLogin, openAtLogin bool
	quits                         int
	logs                          string
	languages, schemes            []string
	menu                          *mygo.Menu
	second                        func([]string, string)
	openURL                       func(string)
	activate                      func(bool)
	onQuit                        func()
}

func (a *fakeApp) SetName(string) {}
func (a *fakeApp) Path(mygo.PathName) (string, error) {
	return a.logs, nil
}
func (a *fakeApp) RequestSingleInstanceLock() bool { return !a.running }
func (a *fakeApp) OnSecondInstance(fn func([]string, string)) func() {
	a.second = fn
	return nil
}
func (a *fakeApp) OnOpenURL(fn func(string)) func() { a.openURL = fn; return nil }
func (a *fakeApp) OnActivate(fn func(bool)) func()  { a.activate = fn; return nil }
func (a *fakeApp) RegisterURLScheme(s string) error {
	a.schemes = append(a.schemes, s)
	return nil
}
func (a *fakeApp) WasOpenedAtLogin() bool       { return a.atLogin }
func (a *fakeApp) SetOpenAtLogin(on bool) error { a.openAtLogin = on; return nil }
func (a *fakeApp) PreferredLanguages() []string { return a.languages }
func (a *fakeApp) SetMenu(m *mygo.Menu)         { a.menu = m }
func (a *fakeApp) Quit()                        { a.quits++ }
func (a *fakeApp) OnQuit(fn func()) func()      { a.onQuit = fn; return nil }

type fakeTray struct {
	options []mygo.TrayOptions
	click   func()
}

func (f *fakeTray) OnClick(fn func()) func() { f.click = fn; return nil }

// standIn has the package run as on system, against a fake app and tray.
func standIn(t *testing.T, system string) (*fakeApp, *fakeTray) {
	a, tray := &fakeApp{logs: t.TempDir()}, &fakeTray{}
	oldBackend, oldList := connections.DefaultBackend, project.ListRemoteDirectories
	oldGOOS, oldApp, oldTray, oldLog := goos, app, newTray, slog.Default()
	flags, out := log.Flags(), log.Writer()
	goos, app = system, a
	newTray = func(o mygo.TrayOptions) (trayIconClicks, error) {
		tray.options = append(tray.options, o)
		return tray, nil
	}
	t.Cleanup(func() {
		if logging != nil {
			logging.Close()
		}
		connections.DefaultBackend, project.ListRemoteDirectories = oldBackend, oldList
		goos, app, newTray, window, logging = oldGOOS, oldApp, oldTray, nil, nil
		slog.SetDefault(oldLog)
		log.SetFlags(flags)
		log.SetOutput(out)
	})
	return a, tray
}

func newWindow(t *testing.T) *mygo.Window {
	w := mygo.NewWindow(mygo.WindowOptions{Content: ui.View(func() {})})
	t.Cleanup(w.Destroy)
	return w
}

func TestSecondInstanceExits(t *testing.T) {
	a, _ := standIn(t, "windows")
	a.running = true
	if Prepare(logs, nil) {
		t.Error("a second instance goes on")
	}
	if len(a.schemes) != 0 {
		t.Errorf("a second instance registered %q", a.schemes)
	}
	if _, err := os.Stat(filepath.Join(a.logs, "aghub.log")); err == nil {
		t.Error("a second instance opened the first one's log")
	}
}

func TestPagesConnectOverSSH(t *testing.T) {
	a, _ := standIn(t, "darwin")
	if !Prepare(logs, nil) {
		t.Fatal("the first instance exits")
	}
	defer a.onQuit()
	version, err := connections.DefaultBackend.LocalAPIVersion(t.Context())
	if err != nil || version != remoteVersion || project.ListRemoteDirectories == nil {
		t.Errorf("no SSH: %q %v", version, err)
	}
}

func TestLaunchesBringTheWindowBack(t *testing.T) {
	for _, system := range []string{"windows", "darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			a, _ := standIn(t, system)
			var links []string
			if !Prepare(logs, func(intent *logic.DeepLinkIntent, _ string) { links = append(links, intent.Name) }) {
				t.Fatal("the first instance exits")
			}
			w := newWindow(t)
			Attach(w, i18n.Load("en"), nil)
			for from, launch := range map[string]func(){
				"a second start": func() { a.second(nil, "") },
				"a link":         func() { a.openURL("aghub://import?type=skill&source=owner/repo&name=probe") },
				"the Dock":       func() { a.activate(false) },
			} {
				w.Hide()
				if launch(); !w.IsVisible() {
					t.Errorf("%s leaves the window hidden", from)
				}
				w.Show()
				w.Minimize()
				if launch(); !w.IsVisible() || w.IsMinimized() {
					t.Errorf("%s leaves the window minimized", from)
				}
			}
			if want := []string{"probe", "probe"}; !slices.Equal(links, want) {
				t.Errorf("links %q, want %q", links, want)
			}
			w.Hide()
			// The Dock with a window already up is the system's to handle.
			if a.activate(true); w.IsVisible() {
				t.Error("activation with a visible window shows the hidden one")
			}
		})
	}
}

// macOS takes the scheme from the bundle, so its configuration has to name it.
func TestMacBundleDeclaresTheScheme(t *testing.T) {
	b, err := os.ReadFile("../../ci/macos/mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Name, Identifier string
		URLSchemes       []string
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.URLSchemes, []string{scheme}) {
		t.Errorf("the bundle declares %q", c.URLSchemes)
	}
	if c.Name != name || c.Identifier == "com.akrc.aghub" {
		t.Errorf("%s (%s) is not apart from the installed app", c.Name, c.Identifier)
	}
}

func TestURLScheme(t *testing.T) {
	for system, want := range map[string][]string{"windows": {"aghub"}, "linux": {"aghub"}, "darwin": nil} {
		// A subtest each, so the log file is closed before its directory goes,
		// which Windows insists on.
		t.Run(system, func(t *testing.T) {
			a, _ := standIn(t, system)
			Prepare(logs, nil)
			if !slices.Equal(a.schemes, want) {
				t.Errorf("registers %q, want %q", a.schemes, want)
			}
		})
	}
}

func TestStartHidden(t *testing.T) {
	for _, c := range []struct {
		system             string
		minimized, atLogin bool
		want               bool
	}{
		{"windows", false, false, false},
		{"windows", true, false, true},
		{"windows", false, true, true},
		{"darwin", true, true, false},
		{"linux", true, true, false},
	} {
		a, _ := standIn(t, c.system)
		a.atLogin = c.atLogin
		if got := StartHidden(c.minimized); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestAutostart(t *testing.T) {
	a, _ := standIn(t, "windows")
	for _, c := range []struct {
		value string
		on    bool
	}{{"on", true}, {"off", false}} {
		if err := SetAutostart(c.value); err != nil || a.openAtLogin != c.on {
			t.Errorf("%q: on %v, %v", c.value, a.openAtLogin, err)
		}
	}
	a.openAtLogin = true
	if err := SetAutostart("yes"); err == nil || !a.openAtLogin {
		t.Errorf("\"yes\": on %v, %v", a.openAtLogin, err)
	}
	a, _ = standIn(t, "darwin")
	if err := SetAutostart("on"); err == nil || a.openAtLogin {
		t.Errorf("darwin: on %v, %v", a.openAtLogin, err)
	}
}

func TestTray(t *testing.T) {
	a, tray := standIn(t, "windows")
	a.languages = []string{"zh-TW", "en-US"}
	w := newWindow(t)
	Attach(w, i18n.Load("en"), nil)
	if len(tray.options) != 1 || tray.options[0].ToolTip != "aghub" || len(tray.options[0].Icon) == 0 {
		t.Fatalf("tray %+v", tray.options)
	}
	items := tray.options[0].Menu.Items()
	if len(items) != 3 || items[0].Label != "顯示 aghub" || items[2].Label != "退出 aghub" {
		t.Fatalf("menu of %d items", len(items))
	}
	w.Hide()
	if items[0].Click(items[0], nil); !w.IsVisible() {
		t.Error("Show leaves the window hidden")
	}
	w.Hide()
	tray.click()
	tray.click()
	if !w.IsVisible() {
		t.Error("a double click leaves the window hidden")
	}
	if items[2].Click(items[2], nil); a.quits != 1 {
		t.Errorf("Quit quit %d times", a.quits)
	}
}

func TestWindowsKeepsTheWindowInTheTray(t *testing.T) {
	standIn(t, "windows")
	w := newWindow(t)
	Attach(w, i18n.Load("en"), nil)

	w.Close()
	if w.IsDestroyed() || w.IsVisible() {
		t.Fatalf("close: destroyed %v, visible %v", w.IsDestroyed(), w.IsVisible())
	}
	restore()
	if !w.IsVisible() {
		t.Fatal("not shown again")
	}
	w.Minimize()
	if w.IsVisible() {
		t.Error("minimize left it in the taskbar")
	}
	restore()
	if !w.IsVisible() || w.IsMinimized() {
		t.Errorf("after restore: visible %v, minimized %v", w.IsVisible(), w.IsMinimized())
	}
}

func TestQuitClosesTheWindow(t *testing.T) {
	standIn(t, "windows")
	w := newWindow(t)
	Attach(w, i18n.Load("en"), nil)
	// The windows hear of the quit; the tests' app stays.
	off := mygo.App.OnWillQuit(func(e *mygo.QuitEvent) { e.PreventDefault() })
	defer off()
	mygo.App.Quit()
	done := make(chan struct{}) // Quit only posts
	mygo.App.WhenReady(func() { close(done) })
	<-done
	if !w.IsDestroyed() {
		t.Error("the window refused to close for a quit")
	}
}

func TestElsewhereTheSystemClosesAndMinimizes(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) {
			_, tray := standIn(t, system)
			w := newWindow(t)
			Attach(w, i18n.Load("en"), nil)
			w.Minimize()
			if !w.IsVisible() || !w.IsMinimized() {
				t.Errorf("minimize: visible %v, minimized %v", w.IsVisible(), w.IsMinimized())
			}
			w.Restore()
			w.Close()
			if !w.IsDestroyed() {
				t.Error("the window outlived its close")
			}
			if len(tray.options) != 0 {
				t.Error("a tray outside Windows")
			}
		})
	}
}

func TestMacMenu(t *testing.T) {
	a, _ := standIn(t, "darwin")
	var went []string
	Attach(newWindow(t), i18n.Load("en"), func(route string) { went = append(went, route) })
	var labels []string
	var chosen []*mygo.MenuItem
	for _, top := range a.menu.Items() {
		labels = append(labels, top.Label)
		for _, item := range top.Submenu {
			if item.Click != nil {
				chosen = append(chosen, item)
			}
		}
	}
	if want := []string{"aghub", "Agent", "Edit", "Control"}; !slices.Equal(labels, want) {
		t.Errorf("menus %q, want %q", labels, want)
	}
	for _, item := range chosen {
		item.Click(item, nil)
	}
	want := []string{"/settings?tab=application", "/settings", "/skills-sh", "/mcp"}
	if !slices.Equal(went, want) {
		t.Errorf("went to %q, want %q", went, want)
	}
}

// As lib.rs localized_tray_text.
func TestTrayText(t *testing.T) {
	for locale, want := range map[string]string{
		"zh-Hant-TW": "顯示 aghub", "zh_TW": "顯示 aghub", "zh-HK": "顯示 aghub",
		"zh-CN": "显示 aghub", "zh-Hans-TW": "显示 aghub", "en-US": "Show aghub", "": "Show aghub",
	} {
		if show, _ := trayText(locale); show != want {
			t.Errorf("trayText(%q) = %q, want %q", locale, show, want)
		}
	}
}

func TestDoubleClick(t *testing.T) {
	at, n := time.Unix(1000, 0), 0
	click := doubleClick(func() time.Time { return at }, func() { n++ })
	for _, step := range []struct {
		after time.Duration
		want  int
	}{{0, 0}, {100 * time.Millisecond, 1}, {100 * time.Millisecond, 1}, {time.Second, 1}, {400 * time.Millisecond, 2}} {
		at = at.Add(step.after)
		if click(); n != step.want {
			t.Errorf("after %v: %d, want %d", step.after, n, step.want)
		}
	}
}

func TestAWindowTallerThanTheWorkAreaIsShrunk(t *testing.T) {
	// 1920x1080 at 150%, with the taskbar.
	displays := []mygo.Display{{WorkArea: mygo.Rectangle{Width: 1280, Height: 672}}}
	got := fitWorkArea(mygo.Rectangle{X: 26, Y: 26, Width: 1203, Height: 731}, displays)
	if want := (mygo.Rectangle{X: 26, Y: 0, Width: 1203, Height: 672}); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	// One that fits stays where the user put it, even partly off screen.
	fits := mygo.Rectangle{X: 1000, Y: 300, Width: 1100, Height: 600}
	if got := fitWorkArea(fits, displays); got != fits {
		t.Errorf("got %v, want %v", got, fits)
	}
}
