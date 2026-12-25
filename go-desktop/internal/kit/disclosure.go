package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FoldItem is one section of an accordion.
type FoldItem struct {
	Title string
	Open  *ui.Signal[bool]
	Body  func()
	// Head draws the title's row up to the chevron in place of Title, which
	// stays the name; what should push the chevron to the end grows.
	Head func()
	// Bare leaves out the body's padding and its small muted text, as a list
	// of rows with their own.
	Bare bool
}

// foldLook is what the app's accordions differ in.
type foldLook struct {
	hover, line s.Color // unset for none
	inset       float32 // of the line, either end
	radius      float32 // of the first and the last title
	icon, up    string  // the chevrons of a closed and an open one
}

// AccordionGroup is HeroUI's surface accordion: sections in one card, each
// opening on its own, with a hairline between them.
func AccordionGroup(items []FoldItem) ui.Element {
	return folds(items, foldLook{
		hover: Default, line: Foreground.Alpha(.06), inset: Space3, radius: RadiusCard,
		icon: "SelectChevron", up: "SelectChevronUp",
	}).Style(s.Background(Surface), s.Radius(RadiusCard))
}

// PlainAccordion is HeroUI's Accordion on no surface of its own, with a line
// between the sections, as the plugin lists. The app's p-1 and p-2 go on the
// result.
func PlainAccordion(items []FoldItem) ui.Element {
	return folds(items, foldLook{hover: Foreground.Alpha(.03), line: Separator, icon: "ChevronDownOutline", up: "ChevronUpOutline"})
}

// QuietAccordion is a PlainAccordion without lines (hideSeparator), whose
// titles show no hover, as the app has it for the models of a provider; its
// background and corners go on the result. Unlike the app's they keep the focus
// ring, without which the keyboard is lost.
func QuietAccordion(items []FoldItem) ui.Element {
	return folds(items, foldLook{icon: "SelectChevron", up: "SelectChevronUp"})
}

func folds(items []FoldItem, look foldLook) ui.Element {
	col := ui.Column().Style(s.NoShrink(true), s.Align(s.Stretch))
	col.Children(func() {
		for i, item := range items {
			ui.Column().Style(s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
				var top, bottom float32
				if i == 0 {
					top = look.radius
				}
				if i == len(items)-1 {
					bottom = look.radius
				}
				fold := ui.CollapsibleBase(item.Open)
				fold.Trigger.Style(
					s.Padding(Space4), s.Gap(Space2), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
					s.Radius(top, top, bottom, bottom),
					// The last one is square below once its panel shows.
					s.When(item.Open.Get, s.Radius(top, top, 0, 0)),
				).Label(item.Title).FocusRing(true)
				if look.hover.IsSet() {
					fold.Trigger.Style(s.When(func() bool { return !item.Open.Get() }, s.Hover(s.Background(look.hover))))
				}
				fold.Trigger.Children(func() {
					if item.Head != nil {
						item.Head()
					} else {
						Line(item.Title, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), s.Grow(1))
					}
					chevron(item.Open, look.icon, look.up, Muted)
				})
				fold.Panel(func(panel ui.Element) {
					panel.Style(s.Align(s.Stretch))
					if !item.Bare {
						panel.Style(s.Padding(0, Space4, Space4, Space4),
							s.TextColor(Muted), s.FontSize(TextSm), s.FixedLineHeight(LineSm))
					}
					item.Body()
				})
				if i < len(items)-1 && look.line.IsSet() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Bottom(0), s.Left(look.inset), s.Right(look.inset), s.Height(1),
						s.Background(look.line),
					)
				}
			})
		}
	})
	return col
}

func chevron(open *ui.Signal[bool], down, up string, color s.Color) {
	ui.DynamicOn(open.Get, func(open bool) {
		if open {
			Icon(up, Space4, color)
		} else {
			Icon(down, Space4, color)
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
			chevron(open, "SelectChevron", "SelectChevronUp", Foreground)
		})
		fold.Panel(func(panel ui.Element) {
			panel.Style(s.Padding(Space2), s.Align(s.Stretch))
			body()
		})
	})
}
