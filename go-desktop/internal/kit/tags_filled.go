package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FilledTagGroup is TagGroup as React's AgentSelector draws its "secondary"
// variant: a chosen tag keeps the fill and only its text turns accent. invalid
// frames every tag.
func FilledTagGroup(label string, options []Option, selected *ui.Signal[[]string], invalid bool) ui.Element {
	g := ui.Row().Style(s.Wrap(true), s.Gap(Space1_5), s.Align(s.Center)).Role(ui.RoleList).Label(label).Multiselectable(true)
	g.Children(func() {
		prev, next := []ui.Key{ui.KeyLeft, ui.KeyUp}, []ui.Key{ui.KeyRight, ui.KeyDown}
		choices(options, selected, pickMany, prev, next, func(el ui.Element, _ func() bool) {
			el.Style(s.PaddingX(Space2), s.PaddingY(Space1), s.Radius(RadiusField), s.Cursor(s.CursorPointer), s.Background(SurfaceSecondary))
			if invalid {
				el.Style(s.BorderWidth(1), s.BorderColor(Danger))
			}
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
