// Package kit is the look shared by the ported screens: the theme's tokens in
// this file, the components in the others.
package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The colors of crates/desktop/src/styles/theme.css, light then dark, every
// one of hue 253.83 unless it says otherwise.
var (
	Accent           = pair(ok(.6204, .195), ok(.6204, .195))
	AccentForeground = pair(ok(.9911, 0), ok(.9911, 0))
	Background       = pair(ok(.9702, .002), ok(.12, .002))
	Border           = pair(ok(.90, .002), ok(.28, .002))
	Danger           = pair(s.Oklch(.6532, .2337, 25.74), s.Oklch(.594, .1975, 24.63))
	Default          = pair(ok(.94, .002), ok(.274, .002))
	Foreground       = pair(ok(.2103, .002), ok(.9911, .002))
	Muted            = pair(ok(.5517, .004), ok(.705, .004))
	Overlay          = pair(ok(1, .0006), ok(.2103, .004))
	Scrollbar        = pair(ok(.871, .002), ok(.705, .002))
	Separator        = pair(ok(.92, .002), ok(.25, .002))
	Success          = pair(s.Oklch(.7329, .1943, 150.81), s.Oklch(.7329, .1943, 150.81))
	Surface          = pair(ok(1, .001), ok(.2103, .004))
	SurfaceSecondary = pair(ok(.9524, .0016), ok(.257, .003))
	Warning          = pair(s.Oklch(.7819, .1591, 72.33), s.Oklch(.8203, .1394, 76.34))
)

// The tokens @heroui/styles derives from them, as the browser computed them.
var (
	// Text of secondary and tertiary buttons (accent-soft-foreground).
	AccentSoftForeground = pair(ok(.49737, .1371), ok(.7215, .14236))
	// Text of default chips and ghost buttons (default-foreground).
	DefaultForeground = pair(ok(.2103, .0059), ok(.9911, 0))
	DefaultHover      = pair(ok(.9123, .0021), ok(.3036, .0019))
	AccentHover       = pair(ok(.6575, .1755), ok(.6575, .1755))
)

// Corner radii in DIPs: --radius is 8, --field-radius 12.
const (
	RadiusSm    = 6  // rounded-md
	Radius      = 8  // rounded-lg
	RadiusField = 12 // inputs and select triggers
	RadiusItem  = 16 // list box items, chips
	RadiusCard  = 24 // cards, accordions, buttons
)

// Tailwind's 4px spacing scale, for gaps, paddings and margins: Space1_5 is the
// 1.5 of gap-1.5.
const (
	Space0_5 = 2
	Space1   = 4
	Space1_5 = 6
	Space2   = 8
	Space2_5 = 10
	Space3   = 12
	Space3_5 = 14
	Space4   = 16
	Space5   = 20
	Space6   = 24
)

// Text sizes and their line heights (text-xs, text-sm, text-lg, text-xl).
const (
	TextXS, LineXS = 12, 16
	TextSm, LineSm = 14, 20
	TextLg, LineLg = 18, 28
	TextXl, LineXl = 20, 28
)

// SurfaceShadow is --surface-shadow and --field-shadow, which dark has not.
var SurfaceShadow = []s.BoxShadow{
	{Y: 2, Blur: 4, Color: shade(.04)},
	{Y: 1, Blur: 2, Color: shade(.06)},
	{Blur: 1, Color: shade(.06)},
}

// FocusShadow is HeroUI's ring around a focused field. The ring comes last:
// MyGo paints the last shadow on top, CSS the first.
var FocusShadow = append(SurfaceShadow[:len(SurfaceShadow):len(SurfaceShadow)], s.BoxShadow{Spread: 2, Color: Accent})

// ShadowSm is Tailwind's shadow-sm, the same in dark.
var ShadowSm = []s.BoxShadow{
	{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .1)},
	{Y: 1, Blur: 2, Spread: -1, Color: s.RGBA(0, 0, 0, .1)},
}

func shade(a float32) s.Color { return pair(s.RGBA(0, 0, 0, a), s.Transparent) }

func ok(l, c float32) s.Color { return s.Oklch(l, c, 253.83) }

func pair(light, dark s.Color) s.Color { return s.LightDark(light, dark) }

// Themes gives MyGo's own drawing (tooltips, menus, carets, focus rings,
// scroll bars) the same colors. It goes on every window.
func Themes(c *ui.Context) {
	theme := func(base *ui.Theme) *ui.Theme {
		t := *base
		side := func(col s.Color) s.Color { return base.Resolve(col) }
		t.Background = side(SurfaceSecondary)
		t.Surface = side(Overlay)
		t.SurfaceHover = side(Default)
		t.Border = side(Border)
		t.Text = side(Foreground)
		t.TextMuted = side(Muted)
		t.Accent = side(Accent)
		t.AccentText = side(AccentForeground)
		t.Danger = side(Danger)
		t.Warning = side(Warning)
		t.Success = side(Success)
		t.Focus = side(Accent)
		t.Scrollbar = side(Scrollbar)
		t.FontSize = TextSm
		return &t
	}
	c.SetThemes(theme(ui.LightTheme()), theme(ui.DarkTheme()))
}
