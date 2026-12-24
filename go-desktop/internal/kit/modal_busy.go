package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ModalBusy is a Modal whose X is faded and takes no press while busy. As with
// Modal, an app that must stay open then sets open back to true for Escape and
// a press outside.
func ModalBusy(open *ui.Signal[bool], o ModalOptions, busy func() bool, body, footer func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Children(func() {
			CloseButton(o.Close, func() { open.Set(false) }).
				Style(s.Position(s.Absolute), s.Top(Space4), s.Right(Space4), s.Disabled(s.Opacity(.5))).Disabled(busy)
			heading(o.Title)
			dialogBody(body)
			dialogFooter(footer)
		})
	})
}
