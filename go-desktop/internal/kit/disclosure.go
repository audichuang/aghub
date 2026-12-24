package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FoldItem is one section of an AccordionGroup.
type FoldItem struct {
	Title string
	Open  *ui.Signal[bool]
	Body  func()
}

// AccordionGroup is HeroUI's surface accordion: sections in one card, each
// opening on its own, with a hairline between them.
func AccordionGroup(items []FoldItem) ui.Element {
	card := ui.Column().Style(s.Background(Surface), s.Radius(RadiusCard), s.NoShrink(true), s.Align(s.Stretch))
	card.Children(func() {
		for i, item := range items {
			var top, bottom float32
			if i == 0 {
				top = RadiusCard
			}
			if i == len(items)-1 {
				bottom = RadiusCard
			}
			fold := ui.CollapsibleBase(item.Open)
			fold.Trigger.Style(
				s.Padding(Space4), s.Gap(Space2), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
				s.Radius(top, top, bottom, bottom),
				// The last one is square below once its panel shows.
				s.When(item.Open.Get, s.Radius(top, top, 0, 0)),
				s.When(func() bool { return !item.Open.Get() }, s.Hover(s.Background(Default))),
			).Label(item.Title)
			fold.Trigger.Children(func() {
				Line(item.Title, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), s.Grow(1))
				chevron(item.Open, Muted)
			})
			fold.Panel(func(panel ui.Element) {
				panel.Style(s.Padding(0, Space4, Space4, Space4), s.Align(s.Stretch),
					s.TextColor(Muted), s.FontSize(TextSm), s.FixedLineHeight(LineSm))
				item.Body()
			})
			if i < len(items)-1 {
				ui.Row().Style(s.PaddingX(Space3)).Children(func() {
					ui.Box().Style(s.Height(1), s.Grow(1), s.Background(Foreground.Alpha(.06)))
				})
			}
		}
	})
	return card
}

func chevron(open *ui.Signal[bool], color s.Color) {
	ui.DynamicOn(open.Get, func(open bool) {
		if open {
			Icon("SelectChevronUp", Space4, color)
		} else {
			Icon("SelectChevron", Space4, color)
		}
	})
}

// Disclosure is HeroUI's Disclosure: a title that shows and hides what body
// makes.
func Disclosure(title string, open *ui.Signal[bool], body func()) {
	ui.Column().Style(s.Align(s.Stretch)).Children(func() {
		fold := ui.CollapsibleBase(open)
		fold.Trigger.Style(s.Gap(Space2), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer)).Label(title)
		fold.Trigger.Children(func() {
			Line(title, TextBase, LineBase, Foreground).Style(s.Grow(1))
			chevron(open, Foreground)
		})
		fold.Panel(func(panel ui.Element) {
			panel.Style(s.Padding(Space2), s.Align(s.Stretch))
			body()
		})
	})
}
