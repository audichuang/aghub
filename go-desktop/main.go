// Command go-desktop is the native window of aghub, a prototype over MyGo.
package main

import (
	"errors"
	"flag"
	"log"
	"log/slog"
	"runtime"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go/server"

	// MyGo's own strings, as the menu of a text field.
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// tour, set by the perftour build alone, drives the window to be measured.
var tour func(*mygo.Window, func() *app.Model)

func main() {
	other := flag.String("api", "", "base URL of another aghub-api, for development; default the one inside the app")
	noKeyring := flag.Bool("no-keyring", false, "never open the system keyring, for development")
	lang := flag.String("lang", "", "interface language: en, zh-Hant or zh-Hans; default the system's")
	minimized := flag.Bool("minimized", false, "start in the tray (Windows), as the Tauri build's login item asks")
	autostart := flag.String("autostart", "", "turn start at login \"on\" or \"off\" and exit (Windows)")
	flag.Parse()

	if *autostart != "" {
		if err := platform.SetAutostart(*autostart); err != nil {
			log.Fatal(err)
		}
		return
	}
	prefs, prefsErr := store.OpenDefault()
	if prefsErr != nil {
		prefs = store.Open("") // the defaults
	}
	logs, logsErr := prefs.LogConfig()
	var links platform.Links
	if !platform.Prepare(logs, links.Receive) {
		return
	}
	if prefsErr == nil {
		var theme mygo.ThemeSource
		var stored string
		theme, stored, prefsErr = platform.Preferences(prefs)
		mygo.Theme.SetSource(theme)
		if *lang == "" {
			*lang = stored
		}
	}
	if err := errors.Join(prefsErr, logsErr); err != nil {
		slog.Warn("preferences not applied", "error", err)
	}
	// The server inside the app, started before the window asks for it. Its
	// git, claude and editors are found on the login shell's PATH.
	connect := func() (string, error) { return *other, nil }
	if *other == "" {
		if err := platform.FixPath(); err != nil {
			slog.Warn("PATH of the login shell not read", "error", err)
		}
		connect = func() (string, error) {
			var o server.Options
			if *noKeyring {
				o.Keyring = server.NoKeyring
			}
			s, base, err := platform.StartServer(o)
			if err == nil {
				// The requests in flight finish: one may be writing skills.
				mygo.App.OnQuit(func() { _ = s.Close() })
			}
			return base, err
		}
	}
	// Without declared languages MyGo reports "en" on every system. The list
	// also decides which Chinese glyphs the system's fonts draw.
	languages := []string{"en", "zh-Hant", "zh-Hans"}
	if *lang != "" {
		languages = []string{i18n.Language(*lang)}
	}
	mygo.App.SetLanguages(languages...)

	mygo.App.WhenReady(func() {
		var model *app.Model
		var content func()
		opts := mygo.WindowOptions{
			Title: "aghub",
			Width: 1200, Height: 800,
			MinWidth: 1024, MinHeight: 600,
			// As Tauri sizes it: without this Windows' borders come out of
			// the page's 1200x800.
			UseContentSize: true,
			Hidden:         platform.StartHidden(*minimized),
			TitleBarHeight: 32,
			StateKey:       "main",
			Content: ui.View(func() {
				platform.TagChinese(ui.Current())
				if *lang == "" {
					*lang = ui.Current().Locale()
				}
				table := i18n.Load(*lang)
				links.Ready(ui.Current(), table)
				if content == nil {
					content = app.Start(table, connect, func(base string) *app.Model {
						model = app.New(api.New(base), table, "")
						return model
					})
				}
				// The colors are taken as the view is built, so a contrast theme
				// switched on or off builds it anew.
				c := ui.Current()
				ui.DynamicOn(func() bool { return c.Preferences().HighContrast }, func(bool) { content() })
			}),
		}
		// The view draws the title bar; MyGo keeps the system's window buttons
		// over it on every platform.
		opts.TitleBarStyle = mygo.TitleBarHidden
		if runtime.GOOS == "darwin" {
			// Tauri has them at (16, 18).
			// shortcut: not compared against the Tauri app; MyGo places the close
			// button's top left corner here.
			opts.TrafficLightPosition = &mygo.Point{X: 16, Y: 10}
		}
		w := mygo.NewWindow(opts)
		if tour != nil {
			tour(w, func() *app.Model { return model })
		}
		platform.Attach(w, i18n.Load(mygo.App.Locale()), func(route string) {
			// Before the first frame there is no page to change.
			if model != nil {
				model.Navigate(route)
			}
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
