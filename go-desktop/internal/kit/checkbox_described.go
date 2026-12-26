package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CheckboxDescribed is a Checkbox with a line of help under its label, as the
// install dialogs have. The mark sits halfway down the two lines.
func CheckboxDescribed(checked *ui.Signal[bool], label, description string, o CheckOptions) ui.Element {
	b := ui.CheckboxBase(checked)
	b.Style(s.Gap(Space3), s.Align(s.Center), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.NoShrink(true), faded).
		FocusRing(false).Label(label).Description(description)
	b.Group()
	enterDoesNothing(b)
	b.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if b.FocusVisible() {
			p.FocusRing(ui.Rect{X: r.X, Y: r.Y + (r.H-Space4)/2, W: Space4, H: Space4}, RadiusSm)
		}
	})
	b.Children(func() {
		checkMark(RadiusSm, o, func() ui.CheckState {
			if checked.Get() {
				return ui.CheckOn
			}
			return ui.CheckOff
		}).Style(s.When(checked.Get, s.GroupHover(s.Background(AccentHover))))
		ui.Column().Style(s.Gap(Space0_5), s.Align(s.Start), s.Shrink(1), s.MinWidth(s.Px(0))).Children(func() {
			// HeroUI fades a disabled label twice, on its own and with the whole.
			Text(label, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), faded)
			Text(description, TextXS, LineXS, Muted).Style(s.FontWeight(s.Medium))
		})
	})
	return b
}
