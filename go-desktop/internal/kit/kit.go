package kit

import (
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
	size, line, pad, mark := float32(TextSm), float32(LineSm), float32(16), float32(16)
	switch {
	case height == ButtonXS:
		size, line, pad, mark = TextXS, LineXS, 8, 14
	case height == ButtonSm:
		pad = 12
	}
	if icon != "" && height != ButtonXS {
		pad -= 2
	}
	b := ui.ButtonBase().Style(
		s.Height(height), s.PaddingX(pad), s.Gap(8), s.Radius(RadiusCard), s.NoShrink(true),
		s.Background(bg), s.Hover(s.Background(hover)), s.Cursor(s.CursorPointer),
	)
	if height == ButtonXS {
		b.Style(s.Gap(4), s.PaddingX(6))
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
		s.Height(height), s.PaddingX(4), s.Radius(RadiusItem), s.Align(s.Center),
		s.Justify(s.Center), s.Gap(4), s.Background(bg), s.NoShrink(true),
	)
}

// TextChip is a chip holding just text.
func TextChip(bg s.Color, label string) ui.Element {
	c := Chip(bg, 20)
	c.Children(func() {
		Line(label, TextXS, LineSm, DefaultForeground).Style(s.FontWeight(s.Medium), s.PaddingX(2))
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
	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(16))
}
