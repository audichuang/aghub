package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The browser's own check box, which the source view's install dialog uses in
// place of HeroUI's: Chromium's colors, light then dark.
var (
	nativeCheckBorder = pair(s.RGB(0x76, 0x76, 0x76), s.RGB(0x85, 0x85, 0x85))
	nativeCheckBack   = pair(s.RGB(255, 255, 255), s.RGB(0x3b, 0x3b, 0x3b))
)

// nativeCheckMark is thicker than HeroUI's.
var nativeCheckMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="1 1 14 14" fill="none" stroke="currentColor" stroke-width="2.4"><path d="M3 8.4 6.4 11.8 12.9 4"/></svg>`))

// CheckboxNative is a plain <input type="checkbox"> beside a label in the
// muted text of a dialog, with a line of help under it unless description is
// "".
func CheckboxNative(checked *ui.Signal[bool], label, description string) ui.Element {
	b := ui.CheckboxBase(checked)
	b.Style(s.Gap(Space2), s.Align(s.Start), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.NoShrink(true), faded).
		FocusRing(false).Label(label)
	if description != "" {
		b.Description(description)
	}
	enterDoesNothing(b)
	b.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if b.FocusVisible() {
			p.FocusRing(ui.Rect{X: r.X, Y: r.Y + Space0_5, W: Space4, H: Space4}, 2)
		}
	})
	b.Children(func() {
		box := ui.Box().Style(
			s.Width(Space4), s.Height(Space4), s.MarginTop(Space0_5), s.AlignSelf(s.Start), s.Radius(2), s.Align(s.Center), s.Justify(s.Center),
			s.NoShrink(true), s.BorderWidth(1), s.BorderColor(nativeCheckBorder), s.Background(nativeCheckBack),
			s.When(checked.Get, s.BorderColor(Accent), s.Background(Accent)),
		)
		box.Children(func() {
			ui.Show(checked.Get, func() {
				ui.Icon(nativeCheckMark).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(nativeCheckBack))
			})
		})
		ui.Column().Style(s.Align(s.Start), s.Shrink(1), s.MinWidth(s.Px(0))).Children(func() {
			Text(label, TextSm, LineSm, Muted)
			if description != "" {
				Text(description, TextXS, LineXS, Muted)
			}
		})
	})
	return b
}
