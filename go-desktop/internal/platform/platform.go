// Package platform ties the window to the desktop as the Tauri build does
// (src-tauri/src/lib.rs and src/lib/menu.ts).
package platform

import (
	_ "embed"
	"errors"
	"log"
	"runtime"
	"strings"
	"time"

	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

const (
	// name keeps this build's data, login item and single instance apart from
	// the installed app's.
	name   = "aghub-go-dev"
	scheme = "aghub"
)

// The tray shows the Tauri build's window icon (icons/32x32.png).
//
//go:embed tray.png
var trayIcon []byte

var window *mygo.Window

// Prepare claims the single instance and the deep links; call it on the main
// goroutine before App.Run. It returns false in a second instance, which has
// handed its command line over and must exit. link gets what ParseDeepLink says
// of each URL the app is opened with.
func Prepare(link func(intent *logic.DeepLinkIntent, errKey string)) bool {
	mygo.App.SetName(name)
	if !mygo.App.RequestSingleInstanceLock() {
		return false
	}
	mygo.App.OnSecondInstance(func([]string, string) { restore() })
	mygo.App.OnOpenURL(func(raw string) {
		restore()
		link(logic.ParseDeepLink(raw))
	})
	mygo.App.OnActivate(func(visible bool) {
		if !visible {
			restore()
		}
	})
	// At every launch, as the Tauri build. macOS takes the scheme from the
	// bundle's configuration instead.
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		if err := mygo.App.RegisterURLScheme(scheme); err != nil {
			log.Printf("register %s://: %v", scheme, err)
		}
	}
	return true
}

// StartHidden reports that the window starts in the tray: a login start on
// Windows. minimized is the Tauri build's --minimized, which its Run entry
// still passes after an upgrade in place.
func StartHidden(minimized bool) bool {
	return runtime.GOOS == "windows" && (minimized || mygo.App.WasOpenedAtLogin())
}

// SetAutostart turns the login item "on" or "off"; call it instead of Prepare.
func SetAutostart(value string) error {
	if runtime.GOOS != "windows" {
		return errors.New("start at login is a Windows setting")
	}
	if value != "on" && value != "off" {
		return errors.New("-autostart takes on or off")
	}
	mygo.App.SetName(name)
	return mygo.App.SetOpenAtLogin(value == "on")
}

// Attach gives the main window what its system adds: on Windows the tray, and
// closing and minimizing into it; on macOS the menu bar, whose page items call
// navigate with the React route. Call it once the app is ready.
func Attach(w *mygo.Window, t i18n.Table, navigate func(route string)) {
	attach(runtime.GOOS, w, t, navigate)
}

func attach(goos string, w *mygo.Window, t i18n.Table, navigate func(string)) {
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
		addTray()
	case "darwin":
		mygo.App.SetMenu(appMenu(t, navigate))
	}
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
	if tags := mygo.App.PreferredLanguages(); len(tags) > 0 {
		locale = tags[0]
	}
	show, quit := trayText(locale)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		Icon:    trayIcon,
		ToolTip: "aghub",
		// Windows opens it on a right click only.
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: show, Click: func(*mygo.MenuItem, *mygo.Window) { restore() }},
			mygo.Separator(),
			{Label: quit, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		}),
	})
	if err != nil {
		log.Printf("tray: %v", err)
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
