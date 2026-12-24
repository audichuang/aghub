package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// WarnModal is Modal with the warning triangle before its title, as the delete
// confirmations have it.
func WarnModal(open *ui.Signal[bool], o ModalOptions, body, footer func()) {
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
			// HeroUI's body keeps 3px above and below for focus rings.
			dialogBody(body).Style(s.Padding(Space2+3, 0, 3, 0))
			dialogFooter(footer)
		})
	})
}
