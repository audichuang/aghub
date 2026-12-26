package kit

import (
	"reflect"
	"sync"
	"sync/atomic"
	_ "unsafe"

	s "github.com/egoist/mygo/style"
)

// contrastColors are what a Windows contrast theme says to draw with.
type contrastColors struct{ window, text, highlight, highlightText s.Color }

// The tokens a contrast theme replaces, by what it gives each.
var (
	// Grounds of what is read.
	grounds = []*s.Color{&Background, &Overlay, &Surface, &SurfaceSecondary, &SurfaceTertiary, &FieldHover,
		&AccentSoft, &DangerSoft, &SuccessSoft, &WarningSoft, &nativeCheckBack}
	// Fills that tell a control, a hover or a choice from the ground.
	fills = []*s.Color{&Default, &DefaultHover, &DefaultSoft, &Segment, &AccentSoftHover, &DangerSoftHover}
	// Text, icons and lines.
	inks = []*s.Color{&Foreground, &Muted, &DefaultForeground, &AccentSoftForeground, &DangerSoftForeground,
		&SuccessSoftForeground, &WarningSoftForeground, &Border, &Separator, &Scrollbar, &nativeCheckBorder}
	solids   = []*s.Color{&Accent, &AccentHover, &Danger, &DangerHover, &Success, &SuccessHover, &Warning, &WarningHover}
	onSolids = []*s.Color{&AccentForeground, &DangerForeground, &OnStatus}
)

// adaptive is MyGo's table of the colors LightDark made, which it reads as it
// paints. Rewriting a token's entry recolors what is on screen: building the
// views again for new colors would drop what is typed in a form.
// shortcut: reaches into MyGo v1.0.0-beta.15, and TestContrastRecolorsWhatIsBuilt
// fails if the table moves; drop it once MyGo can change a pair itself.
//
//go:linkname adaptive github.com/egoist/mygo/style.adaptive
var adaptive struct {
	sync.Mutex
	pairs [224][2]s.Color
	index map[[2]s.Color]uint8
	n     atomic.Uint32
}

// designed holds the app's own colors of the entries a contrast theme replaced.
var designed = map[uint64][2]s.Color{}

// slot is where a token's colors are in adaptive: MyGo's tokens of LightDark
// start at 32.
func slot(c s.Color) uint64 { return reflect.ValueOf(c).FieldByName("token").Uint() - 32 }

// recolor draws with the contrast theme c, or with the app's colors again for
// nil: the web view of the Tauri build does this itself (forced colors).
func recolor(c *contrastColors) {
	var to []s.Color
	if c != nil {
		to = []s.Color{c.window, c.window.MixOklab(c.text, .2), c.text, c.highlight, c.highlightText}
	}
	adaptive.Lock()
	defer adaptive.Unlock()
	for i, group := range [][]*s.Color{grounds, fills, inks, solids, onSolids} {
		for _, token := range group {
			at := slot(*token)
			if _, ok := designed[at]; !ok {
				designed[at] = adaptive.pairs[at]
			}
			if c == nil {
				adaptive.pairs[at] = designed[at]
			} else {
				adaptive.pairs[at] = [2]s.Color{to[i], to[i]}
			}
		}
	}
}
