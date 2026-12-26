// Package platform ties the window to the desktop as the Tauri build does
// (src-tauri/src/lib.rs and src/lib/menu.ts).
package platform

import (
	_ "embed"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

const scheme = "aghub"

// name keeps this build's data, login item and single instance apart from the
// installed app's. ci/release links in released, the installed app itself.
var name = "aghub-go-dev"

const released = "aghub"

// The tray shows the Tauri build's window icon (icons/32x32.png).
//
//go:embed tray.png
var trayIcon []byte

var window *mygo.Window

// desktop is what this package asks of mygo.App. The tests stand in for it:
// outside MyGo nothing can activate the app or hand it another launch.
type desktop interface {
	SetName(string)
	SetPath(mygo.PathName, string)
	Path(mygo.PathName) (string, error)
	RequestSingleInstanceLock() bool
	OnSecondInstance(func(args []string, workingDir string)) (off func())
	OnOpenURL(func(url string)) (off func())
	OnActivate(func(hasVisibleWindows bool)) (off func())
	RegisterURLScheme(string) error
	PreferredLanguages() []string
	SetMenu(*mygo.Menu)
	Quit()
	OnQuit(func()) (off func())
}

type trayIconClicks interface{ OnClick(func()) (off func()) }

var (
	goos              = runtime.GOOS
	app     desktop   = mygo.App
	logging io.Closer // for the tests, which remove its directory
	newTray = func(o mygo.TrayOptions) (trayIconClicks, error) { return mygo.NewTray(o) }
)

// Prepare claims the single instance and the deep links; call it on the main
// goroutine before App.Run. It returns false in a second instance, which has
// handed its command line over and must exit. logs limits the log file; link gets what ParseDeepLink says
// of each URL the app is opened with.
func Prepare(logs store.LogConfig, link func(intent *logic.DeepLinkIntent, errKey string)) bool {
	identify()
	if !app.RequestSingleInstanceLock() {
		return false
	}
	// Not in a second instance, which would rotate the first one's file.
	var err error
	if logging, err = startLog(logs); err != nil {
		slog.Warn("no log file", "error", err)
	}
	slog.Info("aghub desktop application setup started")
	connectOverSSH()
	app.OnSecondInstance(func([]string, string) { restore() })
	app.OnOpenURL(func(raw string) {
		restore()
		link(logic.ParseDeepLink(raw))
	})
	app.OnActivate(func(visible bool) {
		if !visible {
			restore()
		}
	})
	if err := repairLogin(); err != nil {
		slog.Warn("start at login not checked", "error", err)
	}
	// At every launch, as the Tauri build. macOS takes the scheme from the
	// bundle's configuration instead.
	if goos == "windows" || goos == "linux" {
		if err := app.RegisterURLScheme(scheme); err != nil {
			slog.Warn("failed to register deep-link schemes", "error", err)
		}
	}
	return true
}

// identify names the app to the system and has it keep its files where the
// Tauri build does: MyGo would name the directories after the app, and "aghub"
// is the server's data root.
func identify() {
	app.SetName(name)
	if name != released {
		return
	}
	prefs, err := store.DefaultPath()
	if err != nil {
		return // and nothing else finds its place either
	}
	data := filepath.Dir(prefs)
	logs := filepath.Join(data, "logs")
	switch goos {
	case "windows":
		logs = filepath.Join(os.Getenv("LOCALAPPDATA"), filepath.Base(data), "logs")
	case "darwin":
		logs = filepath.Join(filepath.Dir(filepath.Dir(data)), "Logs", filepath.Base(data))
	}
	app.SetPath(mygo.PathUserData, data)
	app.SetPath(mygo.PathLogs, logs)
}

// StartHidden reports that the window starts in the tray: a login start on
// Windows, whose Run entry passes --minimized.
func StartHidden(minimized bool) bool { return goos == "windows" && minimized }

// Autostart reports whether the app starts at login; only Windows has the
// setting.
func Autostart() (on, supported bool) {
	if goos != "windows" {
		return false, false
	}
	return loginEntry(), true
}

// SetAutostart turns the login item "on" or "off"; call it instead of Prepare.
func SetAutostart(value string) error {
	if goos != "windows" {
		return errors.New("start at login is a Windows setting")
	}
	if value != "on" && value != "off" {
		return errors.New("-autostart takes on or off")
	}
	return setLoginEntry(value == "on")
}

// Attach gives the main window what its system adds: on Windows the tray, and
// closing and minimizing into it; on macOS the menu bar, whose page items call
// navigate with the React route. Call it once the app is ready.
func Attach(w *mygo.Window, t i18n.Table, navigate func(route string)) {
	window = w
	switch goos {
	case "windows":
		w.OnClose(func(e *mygo.CloseEvent) {
			// A quit, as the tray's, closes it for good.
			if !e.Quitting {
				e.PreventDefault()
				w.Hide()
			}
		})
		w.OnMinimize(w.Hide)
		// MyGo fits a restored window to its display but not a first one: at
		// 150% on a 1080-row screen 800 DIPs reach under the taskbar.
		if !w.IsMaximized() {
			b := w.Bounds()
			if fit := fitWorkArea(b, mygo.Screen.Displays()); fit != b {
				w.SetBounds(fit)
			}
		}
		addTray()
	case "darwin":
		app.SetMenu(appMenu(t, navigate))
	}
}

// fitWorkArea shrinks a window that is larger than the work area of the
// display it is mostly on.
func fitWorkArea(b mygo.Rectangle, displays []mygo.Display) mygo.Rectangle {
	var work mygo.Rectangle
	largest := 0
	for _, d := range displays {
		a := d.WorkArea
		w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
		h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
		if w > 0 && h > 0 && w*h > largest {
			work, largest = a, w*h
		}
	}
	if largest == 0 {
		return b
	}
	if b.Width > work.Width {
		b.X, b.Width = work.X, work.Width
	}
	if b.Height > work.Height {
		b.Y, b.Height = work.Y, work.Height
	}
	return b
}

// restore brings the window back from the tray, the taskbar or behind others.
func restore() {
	if window == nil {
		return
	}
	window.Show()
	window.Restore()
	window.Focus()
}

func addTray() {
	// The system's language, not the app's, as the Tauri build.
	var locale string
	if tags := app.PreferredLanguages(); len(tags) > 0 {
		locale = tags[0]
	}
	show, quit := trayText(locale)
	tray, err := newTray(mygo.TrayOptions{
		Icon:    trayIcon,
		ToolTip: "aghub",
		// Windows opens it on a right click only.
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: show, Click: func(*mygo.MenuItem, *mygo.Window) { restore() }},
			mygo.Separator(),
			{Label: quit, Click: func(*mygo.MenuItem, *mygo.Window) { app.Quit() }},
		}),
	})
	if err != nil {
		slog.Error("tray", "error", err)
		return
	}
	tray.OnClick(doubleClick(time.Now, restore))
}

func trayText(locale string) (show, quit string) {
	locale = strings.ToLower(strings.ReplaceAll(locale, "_", "-"))
	for _, prefix := range []string{"zh-hant", "zh-tw", "zh-hk", "zh-mo"} {
		if strings.HasPrefix(locale, prefix) {
			return "顯示 aghub", "退出 aghub"
		}
	}
	if strings.HasPrefix(locale, "zh") {
		return "显示 aghub", "退出 aghub"
	}
	return "Show aghub", "Quit aghub"
}

// doubleClick calls fn for two clicks close together. MyGo tells of a tray's
// left clicks only, and Windows sends one for each half of a double click.
func doubleClick(now func() time.Time, fn func()) func() {
	var last time.Time
	return func() {
		at := now()
		// shortcut: Windows' default double-click time, not the user's setting.
		if at.Sub(last) > 500*time.Millisecond {
			last = at
			return
		}
		last = time.Time{}
		fn()
	}
}
