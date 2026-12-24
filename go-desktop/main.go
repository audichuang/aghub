// Command go-desktop is the native window of aghub, a prototype over MyGo.
package main

import (
	"flag"
	"log"
	"runtime"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

func main() {
	base := flag.String("api", "http://127.0.0.1:8899/api/v1", "base URL of a running aghub-api")
	lang := flag.String("lang", "", "interface language: en, zh-Hant or zh-Hans; default the system's")
	flag.Parse()

	mygo.App.WhenReady(func() {
		var model *app.Model
		opts := mygo.WindowOptions{
			Title: "aghub",
			Width: 1200, Height: 800,
			MinWidth: 1024, MinHeight: 600,
			TitleBarHeight: 32,
			StateKey:       "main",
			Content: ui.View(func() {
				if *lang == "" {
					*lang = ui.Current().Locale()
				}
				if model == nil {
					model = app.New(api.New(*base), i18n.Load(*lang), "")
				}
				model.View()
			}),
		}
		if runtime.GOOS == "darwin" {
			// Tauri draws the content under the traffic lights, at (16, 18).
			// shortcut: not compared on screen; MyGo places the close button's
			// top left corner here.
			opts.TitleBarStyle = mygo.TitleBarHidden
			opts.TrafficLightPosition = &mygo.Point{X: 16, Y: 10}
		}
		mygo.NewWindow(opts)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
