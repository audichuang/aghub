package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ScrollModal is a Modal at most height percent of the window whose body
// scrolls between heading and footer, fading at its edges, as the app's dialogs
// with a ScrollShadow in Modal.Body, padded by pad. body's parts are gap apart,
// and *scroll is the scrolling element once body has returned.
func ScrollModal(open *ui.Signal[bool], o ModalOptions, height, pad, gap float32, body func(scroll *ui.Element), footer func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Style(s.MaxHeight(s.Percent(height)))
		panel.Children(func() {
			if o.Close != "" {
				closeAt(o.Close, func() { open.Set(false) })
			}
			heading(o.Title)
			var scroll ui.Element
			scroll = ScrollShadow(Space6, func() { body(&scroll) })
			scroll.Style(
				s.Shrink(1), s.Margin(Space2, -3, 0, -3), s.Padding(pad), s.Gap(gap),
				s.TextColor(Muted), s.FontSize(TextSm), s.FixedLineHeight(LineSm),
			)
			if footer != nil {
				dialogFooter(footer)
			}
		})
	})
}
