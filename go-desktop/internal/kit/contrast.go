package kit

import s "github.com/egoist/mygo/style"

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

// designed holds the app's own colors while a contrast theme replaces them.
var designed []s.Color

// recolor draws with the contrast theme c, or with the app's colors again for
// nil. It takes hold of what is built after it: the web view of the Tauri build
// does this itself (forced colors).
func recolor(c *contrastColors) {
	all := [][]*s.Color{grounds, fills, inks, solids, onSolids}
	if designed == nil {
		if c == nil {
			return
		}
		for _, group := range all {
			for _, token := range group {
				designed = append(designed, *token)
			}
		}
	}
	i := 0
	for _, group := range all {
		for _, token := range group {
			*token = designed[i]
			i++
		}
	}
	if c != nil {
		to := []s.Color{c.window, c.window.MixOklab(c.text, .2), c.text, c.highlight, c.highlightText}
		for i, group := range all {
			for _, token := range group {
				*token = to[i]
			}
		}
	}
	// The shadows hold copies of these.
	InvalidShadow[0].Color = Danger
	FocusShadow[len(FocusShadow)-1].Color = Accent
}
