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
	Segment          = pair(ok(1, .002), ok(.3964, .002)) // the chosen tab
	Separator        = pair(ok(.92, .002), ok(.25, .002))
	Success          = pair(s.Oklch(.7329, .1943, 150.81), s.Oklch(.7329, .1943, 150.81))
	Surface          = pair(ok(1, .001), ok(.2103, .004))
	SurfaceSecondary = pair(ok(.9524, .0016), ok(.257, .003))
	Warning          = pair(s.Oklch(.7819, .1591, 72.33), s.Oklch(.8203, .1394, 76.34))
)

// The tokens @heroui/styles derives from them, as the browser computed them.
var (
	// Text of secondary buttons (accent-soft-foreground).
	AccentSoftForeground = pair(ok(.49737, .1371), ok(.7215, .14236))
	// Text of default chips and ghost buttons (default-foreground).
	DefaultForeground = pair(ok(.2103, .0059), ok(.9911, 0))
	DefaultHover      = pair(ok(.9123, .0021), ok(.3036, .0019))
	AccentHover       = pair(ok(.6575, .1755), ok(.6575, .1755))
)

// The rest of @heroui/styles' color-mix() formulas, with the shares it gives
// each theme. MyGo mixes each side of a pair on its own, as the CSS does.
var (
	DangerForeground = pair(ok(.9911, 0), ok(.9911, 0))
	// What is under hovered rows of the coverage page.
	SurfaceTertiary = pair(ok(.9373, .0016), ok(.2721, .003))

	// The text on a solid success or warning chip (eclipse).
	OnStatus = pair(s.Oklch(.2103, .0059, 150.81), s.Oklch(.2103, .0059, 150.81))

	DangerHover  = hover(Danger, DangerForeground)
	SuccessHover = hover(Success, OnStatus)
	WarningHover = hover(Warning, OnStatus)

	AccentSoft      = soft(Accent, .15, .12)
	AccentSoftHover = soft(Accent, .20, .16)
	DangerSoft      = soft(Danger, .15, .15)
	DangerSoftHover = soft(Danger, .20, .20)
	SuccessSoft     = soft(Success, .15, .12)
	WarningSoft     = soft(Warning, .15, .12)
	DefaultSoft     = soft(Default, .50, .50)

	DangerSoftForeground  = softText(Danger, .70, .40, .80, .30)
	SuccessSoftForeground = softText(Success, .80, .60, .80, .30)
	WarningSoftForeground = softText(Warning, .80, .70, .80, .30)

	// A hovered field (field-hover), 90% of the field and 2% of its text,
	// which leaves it 92% opaque; a hovered secondary one is DefaultHover.
	FieldHover = pair(ok(.9823, .001), ok(.2266, .004)).Alpha(.92)
)

// Backdrop dims the window behind a dialog.
var Backdrop = pair(s.RGBA(0, 0, 0, .5), s.RGBA(0, 0, 0, .6))

// OverlayShadow is --overlay-shadow, of popovers, menus, dialogs and toasts:
// a lit inner edge in dark, three drops in light.
var OverlayShadow = []s.BoxShadow{
	{Y: 2, Blur: 8, Color: shade(.06)},
	{Y: -6, Blur: 12, Color: shade(.03)},
	{Y: 14, Blur: 28, Color: shade(.08)},
	{Blur: 1, Inset: true, Color: pair(s.Transparent, s.RGBA(255, 255, 255, .3))},
}

// InvalidShadow is the 1px outline of a field with an error.
var InvalidShadow = []s.BoxShadow{{Spread: 1, Color: Danger}}

// hover is color-mix(in oklab, base 90%, its foreground 10%).
func hover(base, on s.Color) s.Color {
	l, d := sides(base)
	ol, od := sides(on)
	return pair(l.MixOklab(ol, .1), d.MixOklab(od, .1))
}

// sides returns a color's two themes. LightDark gives a plain color when
// they are the same, as the accent's are.
func sides(c s.Color) (light, dark s.Color) {
	if l, d, ok := c.Pair(); ok {
		return l, d
	}
	return c, c
}

// soft is color-mix(in oklab, c share%, transparent).
func soft(c s.Color, light, dark float32) s.Color {
	l, d := sides(c)
	return pair(l.Alpha(light), d.Alpha(dark))
}

// softText is color-mix(in oklab, c a%, foreground b%), whose shares CSS
// scales to 100% together.
func softText(c s.Color, a, b, darkA, darkB float32) s.Color {
	l, d := sides(c)
	fl, fd := sides(Foreground)
	return pair(l.MixOklab(fl, b/(a+b)), d.MixOklab(fd, darkB/(darkA+darkB)))
}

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
	Space10  = 40
	Space12  = 48
)

// Text sizes and their line heights (text-xs, text-sm, text-lg, text-xl).
const (
	TextXS, LineXS     = 12, 16
	TextSm, LineSm     = 14, 20
	TextBase, LineBase = 16, 24
	TextLg, LineLg     = 18, 28
	TextXl, LineXl     = 20, 28
)

// faded is HeroUI's look of what is disabled. An opacity of its own fades an
// element as one group, as CSS does; MyGo's own dimming fades each thing it
// draws, so that a button's color shows through its text.
var faded = s.Disabled(s.Opacity(.5))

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

// pair is a token with an entry of its own in MyGo's table, even with one color
// for both themes, so that a contrast theme can replace it (recolor).
func pair(light, dark s.Color) s.Color {
	if light != dark {
		return s.LightDark(light, dark)
	}
	// LightDark gives back a plain color for equal sides: make the entry with a
	// stand-in no other has, then give it the color.
	standIns++
	c := s.LightDark(light, s.RGBA(standIns, 1, 2, 0))
	adaptive.Lock()
	defer adaptive.Unlock()
	adaptive.pairs[slot(c)] = [2]s.Color{light, dark}
	return c
}

var standIns uint8

// Themes gives MyGo's own drawing (tooltips, menus, carets, focus rings,
// scroll bars) the same colors. It goes on every window.
func Themes(c *ui.Context) {
	// The two Windows settings the web view of the Tauri build follows by
	// itself. Text size scales everything there, so it zooms here; a theme the
	// app sets gets neither from MyGo.
	ui.Watch(func() float32 { return c.Preferences().TextScale }, func(z, _ float32) { c.SetZoom(z) })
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
		// HeroUI's ring is 2px, 2px outside the control; its disabled controls
		// are at half opacity, which is MyGo's own.
		t.FocusRingWidth, t.FocusRingOffset = 2, 2
		// Nearly every Tooltip of the app has delay={0}.
		t.TooltipDelay = -1
		return &t
	}
	ui.Watch(func() bool { return c.Preferences().HighContrast }, func(on, _ bool) {
		if on {
			recolor(systemContrast())
		} else {
			recolor(nil)
		}
		// MyGo's theme holds what the tokens show at the time.
		c.SetThemes(theme(ui.LightTheme()), theme(ui.DarkTheme()))
	})
	c.SetTooltipStyle(s.Of(
		s.Padding(Space2), s.Radius(RadiusField), s.Background(Overlay), s.TextColor(Foreground),
		s.FontSize(TextXS), s.FixedLineHeight(LineXS), s.MaxWidth(320), s.BorderWidth(0), s.Shadow(OverlayShadow),
	))
}
