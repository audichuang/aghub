package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DecisionOptions describe a DecisionDialog.
type DecisionOptions struct {
	Title, Keep, Danger, Close string
	// Width is DialogWidth when 0.
	Width float32
	// Disabled keeps Danger from being pressed while it returns true; may be nil.
	Disabled func() bool
	// OnDanger runs before the dialog closes.
	OnDanger func()
}

// DecisionDialog is an AlertDialog whose safe answer is the default: Keep has
// the focus, and Escape, the X and a press outside give it too.
func DecisionDialog(open *ui.Signal[bool], o DecisionOptions, body func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Role(ui.RoleAlertDialog).Children(func() {
			closeAt(o.Close, func() { open.Set(false) })
			ui.Box().Style(
				s.Width(Space10), s.Height(Space10), s.Radius(RadiusCard), s.Background(StatusDanger.soft()),
				s.Align(s.Center), s.Justify(s.Center), s.AlignSelf(s.Start), s.MarginBottom(Space3), s.NoShrink(true),
			).Children(func() { Icon(StatusDanger.icon(), Space5, StatusDanger.text()) })
			heading(o.Title)
			// The 3px keep the focus rings inside the scroll.
			dialogBody(body).Style(s.Padding(Space2+3, 3, 3, 3))
			dialogFooter(func() {
				Button(Tertiary, ButtonMd, "", o.Keep, func() { open.Set(false) }).AutoFocus()
				danger := Button(Destructive, ButtonMd, "", o.Danger, func() {
					o.OnDanger()
					open.Set(false)
				})
				if o.Disabled != nil {
					danger.Disabled(o.Disabled)
				}
			})
		})
	})
}
