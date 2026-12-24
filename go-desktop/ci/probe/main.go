// Command probe reports what MyGo picks on this system: the language the app
// shows and the font that draws each Chinese character.
package main

import (
	"bytes"
	"fmt"
	"log"
	"runtime"
	"slices"

	mygo "github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/platform"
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
		installed := hanFonts()
		tagged, untagged := report(installed), untagged()
		if runtime.GOOS == "windows" && !(tagged && untagged) {
			log.Fatal("Chinese is not drawn in JhengHei or YaHei, see the lines above")
		}
		mygo.App.Quit()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func hanFonts() (installed []string) {
	for _, f := range ui.FontFamilies() {
		if slices.Contains(candidates, f.Name) {
			installed = append(installed, f.Name)
		}
	}
	fmt.Println("installed Han fonts:", installed)
	return installed
}

// closest names the fonts that draw text most like got, and how many pixels
// they differ in. Several names can be one face; 0 pixels off means that glyph.
func closest(got []byte, installed []string, draw func(family string) []byte) (best []string, off int) {
	off = 1 << 30
	for _, family := range installed {
		n := differing(got, draw(family))
		if n < off {
			best, off = nil, n
		}
		if n == off {
			best = append(best, family)
		}
	}
	return best, off
}

// untagged draws text without a language in a window of an English system,
// with and without what the app does about it, and names the language whose
// drawing that is (report says which font that language takes). Text is not
// compared to a font set by name, whose line metrics move the glyphs.
// ok is whether the app's way always is the zh-Hant one.
func untagged() (ok bool) {
	ok = true
	for _, r := range "技能來源直骨，。" {
		window := func(lang string, tag bool) []byte {
			tt := ui.NewTester(func() {
				if tag {
					platform.TagChinese(ui.Current())
				}
				ui.Text(string(r)).Style(s.FontSize(48)).Lang(lang)
			}, 72, 72)
			defer tt.Close()
			tt.SetLocale("en-US")
			tt.Frame()
			return bytes.Clone(tt.Image().Pix)
		}
		for _, tag := range []bool{false, true} {
			got := window("", tag)
			var same []string
			for _, lang := range []string{"zh-Hant", "zh-Hans", "ja-JP", "ko-KR"} {
				if differing(got, window(lang, false)) == 0 {
					same = append(same, lang)
				}
			}
			fmt.Printf("untagged, TagChinese %-5v %c drawn as %v\n", tag, r, same)
			ok = ok && (!tag || slices.Contains(same, "zh-Hant"))
		}
	}
	return ok
}

// report prints the font each language draws Chinese in. ok is whether both
// Chinese ones exactly match the font Windows has for them.
func report(installed []string) (ok bool) {
	want := map[string]string{"zh-Hant": "Microsoft JhengHei", "zh-Hans": "Microsoft YaHei"}
	ok = true
	for _, lang := range []string{"en-US", "zh-Hant", "zh-Hans"} {
		for _, r := range "技能來源直骨，。" {
			got := draw(string(r), ui.Font{Size: 48, Lang: lang})
			best, off := closest(got, installed, func(family string) []byte {
				return draw(string(r), ui.Font{Size: 48, Lang: lang, Family: family})
			})
			fmt.Printf("lang %-8s %c closest to %v, %d pixels off\n", lang, r, best, off)
			if family := want[lang]; family != "" {
				ok = ok && off == 0 && slices.Contains(best, family)
			}
		}
	}
	return ok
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
