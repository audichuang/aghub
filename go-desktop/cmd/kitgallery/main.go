// Command kitgallery draws every component of internal/kit in its states,
// without a window, on the sheets cmd/kitgallery/react draws with HeroUI, at
// the same places. With -react it compares the two.
//
//	cmd/kitgallery/react/build.sh /tmp/react
//	go run ./cmd/kitgallery -react /tmp/react -out /tmp/native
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
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

const width, height = 880, 560

// how a specimen is made to show a state.
type how int

const (
	hover how = iota
	press
	focus
)

// A state is one only one element of a window can be in, so each forced
// specimen is drawn in a run of its own and copied into the sheet.
type forced struct {
	how how
	// name and nth pick the element among those of that accessible name.
	name string
	nth  int
	// keys move the focus on from the element Tab reaches, as arrows do in a
	// group.
	keys []ui.Key
	// margin is how far round the element the copy reaches, 6 when 0: the
	// ring and the shadow are outside its box.
	margin float32
}

type sheet struct {
	name   string
	view   func()
	forced []forced
	// open drives the sheet into its state, as opening a menu.
	open func(tt *ui.Tester) error
}

func main() {
	react := flag.String("react", "", "directory of the React screenshots, named <sheet>-<theme>.png")
	out := flag.String("out", "", "directory to write to")
	only := flag.String("sheet", "", "draw this sheet alone")
	flag.Parse()
	if *out == "" {
		log.Fatal("-out is required")
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	for _, sh := range sheets() {
		if *only != "" && sh.name != *only {
			continue
		}
		for _, theme := range []string{"light", "dark"} {
			name := sh.name + "-" + theme
			img, err := render(sh, theme == "dark")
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

func start(sh sheet, dark bool) (*ui.Tester, error) {
	tt := ui.NewTester(sh.view, width, height)
	tt.SetDark(dark)
	tt.Advance(time.Second)
	if sh.open != nil {
		if err := sh.open(tt); err != nil {
			tt.Close()
			return nil, err
		}
		tt.Advance(time.Second)
	}
	return tt, nil
}

func render(sh sheet, dark bool) (*image.RGBA, error) {
	tt, err := start(sh, dark)
	if err != nil {
		return nil, err
	}
	img := clone(tt.Image())
	tt.Close()
	for _, f := range sh.forced {
		tt, err := start(sh, dark)
		if err != nil {
			return nil, err
		}
		bounds, err := force(tt, f)
		if err != nil {
			tt.Close()
			return nil, err
		}
		tt.Advance(time.Second)
		margin := f.margin
		if margin == 0 {
			margin = 6
		}
		scale := float32(tt.Image().Bounds().Dx()) / width
		r := image.Rect(
			int((bounds.X-margin)*scale), int((bounds.Y-margin)*scale),
			int((bounds.X+bounds.W+margin)*scale), int((bounds.Y+bounds.H+margin)*scale),
		)
		draw.Draw(img, r, tt.Image(), r.Min, draw.Src)
		tt.Close()
	}
	return img, nil
}

func find(tt *ui.Tester, f forced) (ui.Rect, error) {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Name != f.name || !info.Focusable {
			continue
		}
		if n == f.nth {
			return info.Bounds, nil
		}
		n++
	}
	return ui.Rect{}, fmt.Errorf("no element %d named %q", f.nth, f.name)
}

func force(tt *ui.Tester, f forced) (ui.Rect, error) {
	bounds, err := find(tt, f)
	if err != nil {
		return bounds, err
	}
	switch f.how {
	case hover:
		tt.MoveTo(bounds.Center())
	case press:
		tt.MoveTo(bounds.Center())
		tt.Press(bounds.Center(), 0)
	case focus:
		// Through Tab, so that the ring shows as for a keyboard user.
		for range 200 {
			tt.Key(0, ui.KeyTab)
			if !focused(tt, bounds) {
				continue
			}
			for _, k := range f.keys {
				tt.Key(0, k)
			}
			for _, info := range tt.AccessAll() {
				if info.Focused && info.Focusable {
					return info.Bounds, nil
				}
			}
		}
		return bounds, fmt.Errorf("Tab never reaches %d %q", f.nth, f.name)
	}
	return bounds, nil
}

func focused(tt *ui.Tester, at ui.Rect) bool {
	for _, info := range tt.AccessAll() {
		if info.Focused && info.Bounds == at {
			return true
		}
	}
	return false
}

func clone(img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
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
	fmt.Printf("%-20s %5.2f%% of pixels differ, mean channel delta %.2f\n",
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
