// Command uishots renders the native window in the states the React app was
// captured in, and compares the two. The data is the recordings, or with -api
// and -empty-api two running aghub-api (see scripts/real-api.sh).
package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const width, height = 1200, 800

type refused struct{}

func (refused) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("spawn aghub-api: connection refused")
}

func main() {
	react := flag.String("react", "", "directory of the React screenshots, named <state>-<theme>.png")
	out := flag.String("out", "", "directory to write to")
	full := flag.String("api", "", "aghub-api with skills installed, as http://127.0.0.1:port")
	empty := flag.String("empty-api", "", "aghub-api with none, required with -api")
	outdated := flag.String("outdated", "", "skill to report as updatable (with -api)")
	locale := flag.String("locale", "en-US", "language of dates and of the fonts drawing Chinese; the React baseline is en-US")
	scale := flag.Float64("scale", 1, "device pixels per DIP (not with -react)")
	flag.Parse()
	if (*full == "") != (*empty == "") {
		log.Fatal("-api and -empty-api go together")
	}
	if *out == "" {
		log.Fatal("-out is required")
	}
	if *react != "" && *scale != 1 {
		log.Fatal("-react compares at -scale 1 only")
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	for _, state := range []string{"selected", "search", "empty", "loading", "error", "conn-error"} {
		for _, theme := range []string{"light", "dark"} {
			name := state + "-" + theme
			var o stub.Options
			switch state {
			case "empty":
				o.Empty = true
			case "loading":
				o.Delay = time.Hour
			case "error":
				o.Fail = true
			}
			if *full != "" {
				base := *full
				if state == "empty" {
					base = *empty
				}
				u, err := url.Parse(base)
				if err != nil {
					log.Fatal(err)
				}
				o.Upstream, o.Outdated = u, *outdated
			}
			img, err := render(state, theme == "dark", *locale, float32(*scale), o)
			if err != nil {
				log.Fatalf("%s: %v", name, err)
			}
			save(filepath.Join(*out, name+".png"), img)
			if *react != "" {
				compare(*out, name, filepath.Join(*react, name+".png"), img)
			}
		}
	}
}

func render(state string, dark bool, locale string, scale float32, opts stub.Options) (*image.RGBA, error) {
	server := httptest.NewServer(stub.New(opts))
	defer func() {
		server.CloseClientConnections()
		server.Close()
	}()
	client := api.New(server.URL + "/api/v1")
	if state == "conn-error" {
		client.HTTP = &http.Client{Transport: refused{}}
	}
	// The React run opens the same skill through ?skill=.
	model := app.New(client, i18n.Load("zh-Hant"), "pdf")
	tt := ui.NewTester(model.View, width, height)
	defer tt.Close()
	// The baseline is a browser of this locale, which dates follow.
	tt.SetLocale(locale)
	tt.SetScale(scale)
	tt.SetDark(dark)
	var done func() bool
	if state == "loading" {
		done = model.Ready
	}
	if err := model.Settle(tt, done); err != nil {
		return nil, err
	}
	if state == "search" {
		// Typed as the browser run typed it, which leaves the field focused.
		if err := tt.Focus(i18n.Load("zh-Hant").T("searchSkills")); err != nil {
			return nil, err
		}
		tt.Type("doc")
		tt.Advance(time.Second)
	}
	return tt.Image(), nil
}

// compare writes <name>.side.png (React, native, difference) and prints how
// much of the picture differs.
func compare(out, name, reference string, native *image.RGBA) {
	f, err := os.Open(reference)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	decoded, err := png.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	want := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(want, want.Bounds(), decoded, decoded.Bounds().Min, draw.Src)

	const gap = 12
	side := image.NewRGBA(image.Rect(0, 0, width*3+gap*2, height))
	draw.Draw(side, side.Bounds(), image.NewUniform(color.RGBA{255, 0, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(side, want.Bounds(), want, image.Point{}, draw.Src)
	draw.Draw(side, want.Bounds().Add(image.Pt(width+gap, 0)), native, image.Point{}, draw.Src)

	// A pixel differs when a channel is off by more than tolerance, which
	// leaves out rounding and most of the antialiasing of flat areas.
	const tolerance = 16
	differs, total := 0, 0
	for y := range height {
		for x := range width {
			a, b := want.RGBAAt(x, y), native.RGBAAt(x, y)
			d := max(abs(int(a.R)-int(b.R)), abs(int(a.G)-int(b.G)), abs(int(a.B)-int(b.B)))
			total += d
			shade := a.R/4 + 192
			p := color.RGBA{shade, shade, shade, 255}
			if d > tolerance {
				differs++
				p = color.RGBA{220, 0, 0, 255}
			}
			side.SetRGBA(x+2*(width+gap), y, p)
		}
	}
	save(filepath.Join(out, name+".side.png"), side)
	fmt.Printf("%-18s %5.2f%% of pixels differ, mean channel delta %.2f\n",
		name, 100*float64(differs)/(width*height), float64(total)/(width*height))
}

func abs(v int) int { return max(v, -v) }

func save(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		log.Fatal(err)
	}
	if err := errors.Join(png.Encode(f, img), f.Close()); err != nil {
		log.Fatal(err)
	}
}
