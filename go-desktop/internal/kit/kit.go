package kit

import (
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/assets"
)

var icons sync.Map

// SVG returns an embedded icon by the name gen.mjs gave it.
func SVG(name string) *ui.SVG {
	if v, ok := icons.Load(name); ok {
		return v.(*ui.SVG)
	}
	b, err := assets.FS.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic(err) // embedded at build time
	}
	v := ui.MustParseSVG(b)
	icons.Store(name, v)
	return v
}

// Icon draws an icon size DIPs square.
func Icon(name string, size float32, color s.Color) ui.Element {
	return ui.Icon(SVG(name)).Style(s.Width(size), s.Height(size), s.TextColor(color), s.NoShrink(true))
}

// Text is one size of the type scale.
func Text(text string, size, line float32, color s.Color) ui.Element {
	return ui.Text(text).Style(s.FontSize(size), s.FixedLineHeight(line), s.TextColor(color))
}

// Line is Text kept on one line, cut with an ellipsis.
func Line(text string, size, line float32, color s.Color) ui.Element {
	return Text(text, size, line, color).Style(s.SingleLine(true))
}

// Button variants of HeroUI.
type Variant int

const (
	Primary Variant = iota
	Secondary
	Ghost
)

// Button sizes: the height of HeroUI's sm and md, and the h-6 override.
const (
	ButtonXS = 24
	ButtonSm = 32
	ButtonMd = 36
)

// Button is a HeroUI button: a pill holding an optional icon and a label. A
// nil click leaves it showing and doing nothing.
func Button(v Variant, height float32, icon, label string, click func()) ui.Element {
	bg, hover, fg := s.Transparent, Default, DefaultForeground
	switch v {
	case Primary:
		bg, hover, fg = Accent, AccentHover, AccentForeground
	case Secondary:
		bg, hover, fg = Default, DefaultHover, AccentSoftForeground
	}
	size, line, pad, mark := float32(TextSm), float32(LineSm), float32(Space4), float32(16)
	switch {
	case height == ButtonXS:
		size, line, pad, mark = TextXS, LineXS, Space2, 14
	case height == ButtonSm:
		pad = Space3
	}
	if icon != "" && height != ButtonXS {
		pad -= Space0_5
	}
	b := ui.ButtonBase().Style(
		s.Height(height), s.PaddingX(pad), s.Gap(Space2), s.Radius(RadiusCard), s.NoShrink(true),
		s.Background(bg), s.Hover(s.Background(hover)), s.Cursor(s.CursorPointer),
	)
	if height == ButtonXS {
		b.Style(s.Gap(Space1), s.PaddingX(Space1_5))
	}
	if click != nil {
		b.OnClick(click)
	}
	b.Label(label).Children(func() {
		if icon != "" {
			Icon(icon, mark, fg)
		}
		Line(label, size, line, fg).Style(s.FontWeight(s.Medium))
	})
	return b
}

// IconButton is a ghost button holding one icon, named and tipped by label.
func IconButton(icon string, mark, box float32, color s.Color, label string, click func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Width(box), s.Height(box), s.Radius(box/2), s.NoShrink(true),
		s.Hover(s.Background(Default)), s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(.5)),
	).Label(label).Tooltip(label)
	if click != nil {
		b.OnClick(click)
	}
	b.Children(func() { Icon(icon, mark, color) })
	return b
}

// Chip is HeroUI's small chip; background and foreground say the variant.
func Chip(bg s.Color, height float32) ui.Element {
	return ui.Row().Style(
		s.Height(height), s.PaddingX(Space1), s.Radius(RadiusItem), s.Align(s.Center),
		s.Justify(s.Center), s.Gap(Space1), s.Background(bg), s.NoShrink(true),
	)
}

// TextChip is a chip holding just text.
func TextChip(bg s.Color, label string) ui.Element {
	c := Chip(bg, 20)
	c.Children(func() {
		Line(label, TextXS, LineSm, DefaultForeground).Style(s.FontWeight(s.Medium), s.PaddingX(Space0_5))
	})
	return c
}

// Card is a surface with the theme's shadow.
func Card() ui.Element {
	return ui.Column().Style(
		s.Background(Surface), s.Radius(RadiusCard), s.Shadow(SurfaceShadow), s.NoShrink(true),
	)
}

// Spinner is HeroUI's turning arc.
func Spinner(size float32) ui.Element {
	el := Spin(ui.Box(), 750*time.Millisecond)
	el.Style(s.Width(size), s.Height(size), s.NoShrink(true))
	el.Label("Loading").Children(func() { Icon("Spinner", size, Accent) })
	return el
}

// Spin turns el one round every period for as long as it is drawn.
func Spin(el ui.Element, period time.Duration) ui.Element {
	spin := ui.Loop(period, ui.Linear)
	return el.Style(s.Rotate(func() float32 { return 360 * spin.Get() }))
}

// Centered fills its parent and centers what it holds in a column.
func Centered() ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(Space4))
}

// Section is a titled block of a card.
func Section(title string, body func()) {
	ui.Column().Style(s.Gap(Space3), s.Align(s.Stretch)).Children(func() {
		ui.Text(strings.ToUpper(title)).Role(ui.RoleHeading).Level(3).Style(
			s.FontSize(TextXS), s.FixedLineHeight(LineXS), s.FontWeight(s.Medium),
			s.TextColor(Muted), s.LetterSpacing(0.6),
		)
		body()
	})
}

// Well is a filled row inside a card.
func Well() ui.Element {
	return ui.Row().Style(
		s.Align(s.Center), s.Gap(Space3), s.Padding(Space2, Space3), s.Radius(Radius), s.Background(SurfaceSecondary),
	)
}

// Accordion is a card that opens and closes under its title. An empty subtitle
// leaves the title alone. HeroUI's surface accordion has no shadow, so this is
// not a Card.
func Accordion(title, subtitle string, open *ui.Signal[bool], body func()) {
	ui.Column().Style(
		s.Background(Surface), s.Radius(RadiusCard), s.NoShrink(true), s.Align(s.Stretch), s.Overflow(s.Clip),
	).Children(func() {
		head := ui.ButtonBase().Style(
			s.Padding(Space4), s.Gap(Space2), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
		).Label(title).OnClick(func() { open.Set(!open.Peek()) })
		head.Children(func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Start)).Children(func() {
				Line(title, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium))
				if subtitle != "" {
					Line(subtitle, TextXS, LineXS, Muted)
				}
			})
			ui.DynamicOn(open.Get, func(open bool) {
				if open {
					Icon("ChevronUp", 16, Muted)
				} else {
					Icon("ChevronDown", 16, Muted)
				}
			})
		})
		ui.DynamicOn(open.Get, func(open bool) {
			if open {
				ui.Column().Style(s.Padding(0, Space4, Space4, Space4), s.Align(s.Stretch)).Children(body)
			}
		})
	})
}

// Select is HeroUI's select trigger, showing value and opening menu. It takes
// grow parts of the width its row leaves. An empty icon shows none.
func Select(icon, value, label string, grow float32, menu func(*ui.Menu)) {
	ui.ButtonBase().Style(
		s.Grow(grow), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Height(36),
		s.PaddingLeft(Space3), s.PaddingRight(Space2), s.Radius(RadiusField), s.Background(Default),
		s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
	).Label(label).Value(value).PopoverMenuButton(menu).Children(func() {
		if icon != "" {
			Icon(icon, 16, Muted).Style(s.MarginRight(Space1_5))
		}
		Line(value, TextSm, LineSm, Foreground).Style(s.Grow(1), s.Basis(s.Px(0)))
		Icon("SelectChevron", 16, Muted)
	})
}

// SearchField is HeroUI's search field, bound to query and named by label.
func SearchField(query *ui.Signal[string], label string) {
	field := ui.Row().Style(
		s.Grow(1), s.Basis(s.Px(0)), s.Height(36), s.Align(s.Center), s.PaddingLeft(Space3), s.PaddingRight(Space0_5),
		s.Radius(RadiusField), s.Background(Surface), s.Shadow(SurfaceShadow),
		s.FocusWithin(s.Shadow(FocusShadow)), s.Overflow(s.Clip),
	)
	field.Children(func() {
		Icon("Search", 16, Muted)
		in := ui.TextInputBase(query).Search().Placeholder(label)
		in.Label(label).FocusRing(false).Style(
			s.Grow(1), s.Basis(s.Px(0)), s.PaddingX(Space2), s.Height(20), s.SingleLine(true),
			s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.PlaceholderColor(Muted),
		)
		// HeroUI's SearchField clears on Escape.
		in.OnShortcut(0, ui.KeyEscape, func() { query.Set("") })
	})
}

// Alert is HeroUI's alert with one action below the text.
func Alert(text, action string, click func()) {
	ui.Row().Role(ui.RoleStatus).Style(
		s.Background(Surface), s.Radius(RadiusCard), s.Shadow(SurfaceShadow),
		s.Padding(Space3, Space5), s.Gap(Space5), s.Align(s.Start),
	).Children(func() {
		Icon("Info", 16, AccentSoftForeground).Style(s.MarginTop(Space1), s.AlignSelf(s.Start))
		ui.Column().Style(s.Gap(Space2), s.Align(s.Start)).Children(func() {
			Text(text, TextSm, LineSm, Muted)
			Button(Secondary, ButtonSm, "", action, click)
		})
	})
}
