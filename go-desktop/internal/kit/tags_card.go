package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CardTagGroup is the TagGroup of any number of choices that a dialog lays on
// its card. The app gives these tags a background of their own, which HeroUI's
// chosen and hovered ones do not replace: a chosen tag is told by its text and,
// with mark, a plus after it.
func CardTagGroup(label string, options []Option, selected *ui.Signal[[]string], mark bool) ui.Element {
	g := ui.Row().Style(s.Wrap(true), s.Gap(Space1_5), s.Align(s.Center)).Role(ui.RoleList).Label(label).Multiselectable(true)
	g.Children(func() {
		prev, next := []ui.Key{ui.KeyLeft, ui.KeyUp}, []ui.Key{ui.KeyRight, ui.KeyDown}
		choices(options, selected, pickMany, prev, next, func(el ui.Element, _ func() bool) {
			el.Style(
				s.PaddingX(Space2), s.PaddingY(Space1), s.Gap(Space1_5), s.Radius(RadiusField), s.Cursor(s.CursorPointer),
				s.Background(SurfaceSecondary),
			)
		}, func(o Option, on func() bool) {
			Line(o.Label, TextXS, LineXS, Foreground).Style(s.FontWeight(s.Medium), s.TextColor(func() s.Color {
				if on() {
					return AccentSoftForeground
				}
				return Foreground
			}))
			if mark {
				ui.Show(on, func() { Icon("Plus", Space3, AccentSoftForeground) })
			}
		})
	})
	return g
}
