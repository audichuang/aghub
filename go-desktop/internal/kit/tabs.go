package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Tabs is HeroUI's tab list: a pill holding the tabs, the chosen one raised.
// The arrows, Home and End choose as they move; show the content of
// selected with ui.DynamicOn.
func Tabs(selected *ui.Signal[int], label string, names ...string) ui.Element {
	tabs := ui.TabsBase(selected)
	tabs.List.Label(label).Style(
		s.Direction(s.Horizontal), s.AlignSelf(s.Start), s.NoShrink(true), s.Padding(Space1), s.Radius(20),
		s.Background(Default),
	)
	tabs.List.Children(func() {
		for i, name := range names {
			on := func() bool { return selected.Get() == i }
			tab := tabs.Tab().Label(name).FocusRingOffset(0)
			tab.Style(
				s.Height(ButtonSm), s.PaddingX(Space4), s.Radius(RadiusCard), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.When(on, s.Background(Segment), s.Shadow(SurfaceShadow)),
				s.When(func() bool { return !on() }, s.Hover(s.Opacity(.7))),
			)
			tab.Children(func() {
				Line(name, TextSm, LineSm, Muted).Style(s.FontWeight(s.Medium), s.TextColor(func() s.Color {
					if on() {
						return Foreground
					}
					return Muted
				}))
			})
		}
	})
	return tabs.List
}
