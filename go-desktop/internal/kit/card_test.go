package kit

import (
	"image/color"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pixels are those of the element named name.
func pixels(t *testing.T, tt *ui.Tester, name string) []color.RGBA {
	t.Helper()
	info, ok := tt.AccessNamed(name)
	if !ok {
		t.Fatalf("no %q", name)
	}
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / 800
	b := info.Bounds
	var out []color.RGBA
	for y := int(b.Y * scale); y < int((b.Y+b.H)*scale); y++ {
		for x := int(b.X * scale); x < int((b.X+b.W)*scale); x++ {
			out = append(out, img.RGBAAt(x, y))
		}
	}
	return out
}

// on puts view on a white card.
func on(view func()) func() {
	return func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(Space4), s.Gap(Space4), s.Align(s.Start), s.Background(s.RGB(255, 255, 255))).Children(view)
	}
}

func TestCardTagGroup(t *testing.T) {
	chosen := ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	tt := newTester(t, on(func() {
		CardTagGroup("Agents", []Option{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}}, chosen, true)
	}))
	// The background is the most common color; blue is what the accent paints.
	// Over the whole control, not pixel by pixel: subpixel text rendering on
	// Windows gives black text blue and orange fringes, which cancel out.
	look := func(name string) (background color.RGBA, blue bool) {
		count := map[color.RGBA]int{}
		all, lean := pixels(t, tt, name), 0
		for _, c := range all {
			count[c]++
			lean += int(c.B) - int(c.R)
		}
		blue = lean > 10*len(all)
		for c, n := range count {
			if n > count[background] {
				background = c
			}
		}
		return background, blue
	}
	before, blue := look("Alpha")
	if blue {
		t.Error("a tag not chosen is blue")
	}
	if err := tt.Click("Alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !slices.Equal(chosen.Peek(), []string{"a"}) {
		t.Fatalf("chosen %q", chosen.Peek())
	}
	after, blue := look("Alpha")
	if !blue {
		t.Error("the text of the chosen tag is not in the accent's color")
	}
	if after != before {
		t.Errorf("choosing turned the background from %v to %v", before, after)
	}
	if _, blue := look("Beta"); blue {
		t.Error("the other tag turned blue")
	}
}

func TestCheckboxDescribedDisabled(t *testing.T) {
	tt := newTester(t, on(func() {
		CheckboxDescribed(ui.NewSignal(false), "MMMM", "", CheckOptions{Secondary: true}).Disabled(true)
	}))
	darkest := uint8(255)
	for _, c := range pixels(t, tt, "MMMM") {
		darkest = min(darkest, c.R)
	}
	// Faded twice, 24 comes out at 197 as in the React app; once, at 139.
	if darkest < 185 || darkest > 210 {
		t.Errorf("the disabled label is %d, want about 197", darkest)
	}
}
