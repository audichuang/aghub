package kit

import (
	"image/color"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// painted is the color a box filled with c shows.
func painted(t *testing.T, c s.Color) color.RGBA {
	t.Helper()
	tt := ui.NewTester(func() { ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(c)) }, 4, 4)
	defer tt.Close()
	return tt.Image().RGBAAt(1, 1)
}

// contrast is WCAG's ratio of two colors.
func contrast(a, b color.RGBA) float64 {
	light := func(c color.RGBA) float64 {
		linear := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= .04045 {
				return x / 12.92
			}
			return math.Pow((x+.055)/1.055, 2.4)
		}
		return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
	}
	x, y := light(a), light(b)
	return (max(x, y) + .05) / (min(x, y) + .05)
}

func TestContrastTheme(t *testing.T) {
	before := painted(t, WarningSoftForeground)
	// Windows' "Night sky".
	recolor(&contrastColors{window: s.RGB(0, 0, 0), text: s.RGB(255, 255, 255), highlight: s.RGB(0xd6, 0xb4, 0xfd), highlightText: s.RGB(0x2b, 0x2b, 0x2b)})
	t.Cleanup(func() { recolor(nil) })
	for name, pair := range map[string][2]s.Color{
		"text":            {Foreground, Background},
		"muted":           {Muted, Surface},
		"an update chip":  {WarningSoftForeground, WarningSoft},
		"a default chip":  {DefaultForeground, Default},
		"a button":        {AccentForeground, Accent},
		"a danger button": {DangerForeground, Danger},
		"an accent icon":  {Accent, Surface},
		"an error":        {Danger, Background},
	} {
		if got := contrast(painted(t, pair[0]), painted(t, pair[1])); got < 4.5 {
			t.Errorf("%s: contrast %.2f", name, got)
		}
	}
	recolor(nil)
	if got := painted(t, WarningSoftForeground); got != before {
		t.Errorf("turned off: %v, want %v", got, before)
	}
}
