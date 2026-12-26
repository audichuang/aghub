package kit

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The outline of every kind of field, 1 DIP while it is invalid and 2 with the
// focus in it, looked at in the picture: MyGo tells the input of a group that it
// is invalid and not the group, so the state alone proves nothing.
func TestInvalidOutline(t *testing.T) {
	const top, left = 100, 40
	port := func() GroupElement {
		return NumberField(ui.NewSignal("22"), 1, 65535, NumberOptions{Name: "Name", Decrease: "Less", Increase: "More"})
	}
	key := func() GroupElement {
		group, in := InputGroup(ui.NewSignal("sk"), func() { Button(Ghost, ButtonSm, "", "Show", nil) })
		in.Label("Name")
		return group
	}
	// field puts the control itself at top, 24 under the label's top.
	field := func(control func() ui.Element) func(*ui.Signal[bool]) {
		return func(bad *ui.Signal[bool]) {
			Field("Name", FieldOptions{Error: func() string {
				if bad.Get() {
					return "Required"
				}
				return ""
			}}, control).Style(s.Margin(-24, 0, 0, 0))
		}
	}
	for name, view := range map[string]func(*ui.Signal[bool]){
		"NumberField":          func(bad *ui.Signal[bool]) { port().Invalid(bad.Get) },
		"InputGroup":           func(bad *ui.Signal[bool]) { key().Invalid(bad.Get) },
		"NumberField in Field": field(func() ui.Element { return port().Element }),
		"InputGroup in Field":  field(func() ui.Element { return key().Element }),
		"Input in Field":       field(func() ui.Element { return Input(ui.NewSignal(""), false).Element }),
		"TextArea in Field":    field(func() ui.Element { return TextArea(ui.NewSignal(""), 2, true).Element }),
		"SelectBox in Field": field(func() ui.Element {
			return SelectBox(ui.NewSignal("a"), []string{"a"}, SelectOptions{})
		}),
	} {
		for _, dark := range []bool{false, true} {
			t.Run(name+map[bool]string{false: " light", true: " dark"}[dark], func(t *testing.T) {
				bad := ui.NewSignal(false)
				tt := newTester(t, func() {
					ui.Column().Style(s.Position(s.Absolute), s.Left(left), s.Top(top), s.Width(200), s.Align(s.Stretch)).
						Children(func() { view(bad) })
					ui.Box().Style(s.Position(s.Absolute), s.Left(400), s.Top(top), s.Width(40), s.Height(40), s.Background(Danger))
				})
				tt.SetDark(dark)
				// want is how many DIPs of red there are over the top edge.
				want := func(n int, when string) {
					t.Helper()
					tt.Advance(time.Second)
					img := tt.Image()
					scale := img.Bounds().Dx() / 800
					at := func(x, y int) color.RGBA { return img.RGBAAt(x*scale+scale/2, y*scale+scale/2) }
					red, got := at(420, top+20), 0
					for got < 5 && at(left+100, top-1-got) == red {
						got++
					}
					if got != n {
						t.Errorf("%s: %d DIPs of red over the edge, want %d", when, got, n)
					}
				}
				want(0, "valid")
				bad.Set(true)
				want(1, "invalid")
				press(tt, ui.KeyTab)
				wantFocus(t, tt, "Name", "Tab")
				want(2, "invalid with the focus")
				bad.Set(false)
				want(0, "valid with the focus")
			})
		}
	}
}
