package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SheetModal is a Modal that body lays out itself, edge to edge, as the plugin
// market with its tabs and its footer bar. It grows with its content up to
// maxHeight percent of the window, and close names the X in the corner.
func SheetModal(open *ui.Signal[bool], label, close string, width, maxHeight float32, body func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, width, label)
		panel.Style(s.MaxWidth(s.Percent(96)), s.MaxHeight(s.Percent(maxHeight)), s.Overflow(s.Clip))
		panel.Children(func() {
			body()
			closeAt(close, func() { open.Set(false) })
		})
	})
}

// FullTabs is Tabs across the whole width, each tab an equal share of it.
func FullTabs(selected *ui.Signal[int], label string, names ...string) ui.Element {
	tabs := ui.TabsBase(selected)
	tabs.List.Label(label).Style(
		s.Direction(s.Horizontal), s.AlignSelf(s.Stretch), s.NoShrink(true), s.Padding(Space1), s.Radius(20),
		s.Background(Default),
	)
	tabs.List.Children(func() {
		for i, name := range names {
			on := func() bool { return selected.Get() == i }
			tab := tabs.Tab().Label(name).FocusRingOffset(0)
			tab.Style(
				s.Grow(1), s.Basis(s.Px(0)), s.Height(ButtonSm), s.Radius(RadiusCard), s.Align(s.Center), s.Justify(s.Center),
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

// BusyButton is a Button whose icon turns while busy is true, its label staying.
func BusyButton(v Variant, height float32, icon, label string, busy func() bool, click func()) ui.Element {
	_, _, fg := v.colors()
	b := buttonShell(v, height).Label(label).OnClick(click)
	b.Children(func() {
		ui.DynamicOn(busy, func(on bool) {
			mark := Icon(icon, 16, fg).Style(s.Margin(0, -Space0_5, 0, -Space0_5))
			if on {
				Spin(mark, time.Second)
			}
		})
		Line(label, TextSm, LineSm, fg).Style(s.FontWeight(s.Medium))
	})
	return b
}
