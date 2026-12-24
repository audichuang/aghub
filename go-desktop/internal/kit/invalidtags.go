package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// InvalidTagGroup is a TagGroup of several choices on a card, its tags filled
// and framed red while invalid returns true, which TagGroup cannot draw.
func InvalidTagGroup(label string, options []Option, selected *ui.Signal[[]string], invalid func() bool) ui.Element {
	g := ui.Row().Style(s.Wrap(true), s.Gap(Space1_5), s.Align(s.Center)).Role(ui.RoleList).Label(label).Multiselectable(true)
	g.Children(func() {
		prev, next := []ui.Key{ui.KeyLeft, ui.KeyUp}, []ui.Key{ui.KeyRight, ui.KeyDown}
		choices(options, selected, pickMany, prev, next, func(el ui.Element, on func() bool) {
			el.Style(
				s.PaddingX(Space2), s.PaddingY(Space1), s.Gap(Space1), s.Radius(RadiusField), s.Cursor(s.CursorPointer),
				s.Background(SurfaceSecondary), s.Hover(s.Background(Default)),
				s.When(on, s.Background(AccentSoft), s.Hover(s.Background(AccentSoftHover))),
				s.When(invalid, s.BorderWidth(1), s.BorderColor(Danger)),
			)
		}, func(o Option, on func() bool) {
			Line(o.Label, TextXS, LineXS, DefaultForeground).Style(s.FontWeight(s.Medium), s.TextColor(func() s.Color {
				if on() {
					return AccentSoftForeground
				}
				return DefaultForeground
			}))
		})
	})
	return g
}
