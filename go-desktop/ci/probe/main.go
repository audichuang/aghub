// Command probe reports what MyGo picks on this system: the language the app
// shows and the font that draws each Chinese character.
package main

import (
	"bytes"
	"fmt"
	"log"
	"slices"

	mygo "github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Han fonts Windows and macOS ship.
var candidates = []string{
	"Microsoft JhengHei UI", "Microsoft JhengHei", "Microsoft YaHei UI", "Microsoft YaHei",
	"Yu Gothic UI", "Meiryo UI", "Malgun Gothic", "MingLiU", "PMingLiU", "SimSun",
	"PingFang TC", "PingFang SC", "PingFang HK", "Hiragino Sans",
}

func main() {
	mygo.App.SetLanguages("en", "zh-Hant", "zh-Hans") // as main.go
	// The user's languages only count once the app runs.
	mygo.App.WhenReady(func() {
		fmt.Println("preferred languages:", mygo.App.PreferredLanguages())
		fmt.Println("app locale, as main.go declares:", mygo.App.Locale())
		report()
		mygo.App.Quit()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func report() {

	var installed []string
	for _, f := range ui.FontFamilies() {
		if slices.Contains(candidates, f.Name) {
			installed = append(installed, f.Name)
		}
	}
	fmt.Println("installed Han fonts:", installed)
	for _, lang := range []string{"en-US", "zh-Hant", "zh-Hans"} {
		for _, r := range "技能來源直骨，。" {
			got := draw(string(r), ui.Font{Size: 48, Lang: lang})
			// Several names can be one face; 0 pixels off means that glyph.
			best, off := []string(nil), 1<<30
			for _, family := range installed {
				n := differing(got, draw(string(r), ui.Font{Size: 48, Lang: lang, Family: family}))
				if n < off {
					best, off = nil, n
				}
				if n == off {
					best = append(best, family)
				}
			}
			fmt.Printf("lang %-8s %c closest to %v, %d pixels off\n", lang, r, best, off)
		}
	}
}

func differing(a, b []byte) (n int) {
	for i := 0; i < len(a); i += 4 {
		if !bytes.Equal(a[i:i+4], b[i:i+4]) {
			n++
		}
	}
	return n
}

// draw paints text on a fixed baseline, so two fonts that draw the same glyph
// give the same pixels.
func draw(text string, f ui.Font) []byte {
	return ui.Render(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, _ ui.Rect) {
			p.Glyphs(ui.Shape(text, f), 8, 56, s.RGB(0, 0, 0))
		})
	}, 72, 72, 1).Pix
}
