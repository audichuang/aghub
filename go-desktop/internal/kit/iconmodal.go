package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// IconModal is Modal with an icon before its title, for the headings that
// carry one other than the warning triangle of WarnModal, and for bodies that
// bring their own padding above and below, which WarnModal adds 3px to.
func IconModal(open *ui.Signal[bool], o ModalOptions, icon string, color s.Color, body, footer func()) {
	iconModal(open, o, icon, color, func() { dialogBody(body) }, footer)
}

// WarnIconModal is WarnModal with another icon before its title.
func WarnIconModal(open *ui.Signal[bool], o ModalOptions, icon string, body, footer func()) {
	iconModal(open, o, icon, Warning, func() {
		dialogBody(body).Style(s.Padding(Space2+3, 0, 3, 0))
	}, footer)
}

func iconModal(open *ui.Signal[bool], o ModalOptions, icon string, color s.Color, body, footer func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Children(func() {
			if o.Close != "" {
				closeAt(o.Close, func() { open.Set(false) })
			}
			ui.Row().Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
				Icon(icon, Space5, color)
				heading(o.Title)
			})
			body()
			dialogFooter(footer)
		})
	})
}
