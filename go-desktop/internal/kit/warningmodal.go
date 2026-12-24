package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// WarningModal is a Modal whose heading stands after a warning triangle, as
// the app's confirmations made of a Modal have it.
func WarningModal(open *ui.Signal[bool], o ModalOptions, body, footer func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Children(func() {
			if o.Close != "" {
				closeAt(o.Close, func() { open.Set(false) })
			}
			ui.Row().Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
				Icon("ExclamationTriangle", Space5, Warning)
				heading(o.Title)
			})
			// The 3px the body keeps for focus rings, as in AlertDialog.
			dialogBody(body).Style(s.Padding(Space2+3, 0, 3, 0))
			dialogFooter(footer)
		})
	})
}
