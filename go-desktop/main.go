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

	// MyGo's own strings, as the menu of a text field.
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func main() {
	base := flag.String("api", "http://127.0.0.1:8899/api/v1", "base URL of a running aghub-api")
	lang := flag.String("lang", "", "interface language: en, zh-Hant or zh-Hans; default the system's")
	minimized := flag.Bool("minimized", false, "start in the tray (Windows), as the Tauri build's login item asks")
	autostart := flag.String("autostart", "", "turn start at login \"on\" or \"off\" and exit (Windows)")
	flag.Parse()

	// Without declared languages MyGo reports "en" on every system. The list
	// also decides which Chinese glyphs the system's fonts draw.
	languages := []string{"en", "zh-Hant", "zh-Hans"}
	if *lang != "" {
		languages = []string{i18n.Language(*lang)}
	}
	mygo.App.SetLanguages(languages...)

	if *autostart != "" {
		if err := platform.SetAutostart(*autostart); err != nil {
			log.Fatal(err)
		}
		return
	}
	// Only read here: the file belongs to the installed app too.
	prefs, prefsErr := store.OpenDefault()
	if prefsErr != nil {
		prefs = store.Open("") // the defaults
	}
	logs, logsErr := prefs.LogConfig()
	// The import dialog is not ported: a link only brings the window back.
	first := platform.Prepare(logs, func(intent *logic.DeepLinkIntent, errKey string) {
		if intent == nil {
			slog.Warn("deep link: " + errKey)
			return
		}
		// Not the URL: an MCP link can carry secrets.
		log.Printf("deep link: %s %q", intent.Kind, intent.Name)
	})
	if !first {
		return
	}
	theme, themeErr := prefs.Theme()
	mygo.Theme.SetSource(mygo.ThemeSource(theme))
	if err := errors.Join(prefsErr, logsErr, themeErr); err != nil {
		slog.Warn("preferences not applied", "error", err)
	}

	mygo.App.WhenReady(func() {
		var model *app.Model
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
				if model == nil {
					model = app.New(api.New(*base), i18n.Load(*lang), "")
				}
				model.View()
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
		platform.Attach(w, i18n.Load(mygo.App.Locale()), func(route string) {
			log.Printf("menu: %s is not ported yet", route)
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
