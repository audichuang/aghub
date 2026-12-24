package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CheckboxFadingLabel is a Checkbox whose label fades again while disabled, as
// HeroUI's Label does inside a disabled control.
func CheckboxFadingLabel(checked *ui.Signal[bool], label string, o CheckOptions) ui.Element {
	b := ui.CheckboxBase(checked)
	b.Style(s.Gap(Space3), s.Align(s.Center), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer), s.NoShrink(true), faded).FocusRing(false).Label(label)
	enterDoesNothing(b)
	ringAtStart(b, Space4, Space4, RadiusSm)
	b.Children(func() {
		checkMark(RadiusSm, o, func() ui.CheckState {
			if checked.Get() {
				return ui.CheckOn
			}
			return ui.CheckOff
		})
		Line(label, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), faded)
	})
	return b
}
