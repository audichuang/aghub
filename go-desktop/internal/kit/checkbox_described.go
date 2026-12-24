package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CheckboxDescribed is a Checkbox with a line of help under its label, as the
// install dialogs have. The mark sits level with the label.
func CheckboxDescribed(checked *ui.Signal[bool], label, description string, o CheckOptions) ui.Element {
	b := ui.CheckboxBase(checked)
	b.Style(s.Gap(Space3), s.Align(s.Start), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.NoShrink(true), faded).
		FocusRing(false).Label(label).Description(description)
	enterDoesNothing(b)
	b.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if b.FocusVisible() {
			p.FocusRing(ui.Rect{X: r.X, Y: r.Y + Space0_5, W: Space4, H: Space4}, RadiusSm)
		}
	})
	b.Children(func() {
		checkMark(RadiusSm, o, func() ui.CheckState {
			if checked.Get() {
				return ui.CheckOn
			}
			return ui.CheckOff
		}).Style(s.MarginTop(Space0_5))
		ui.Column().Style(s.Gap(Space0_5), s.Align(s.Start), s.Shrink(1), s.MinWidth(s.Px(0))).Children(func() {
			Text(label, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium))
			Text(description, TextXS, LineXS, Muted)
		})
	})
	return b
}
