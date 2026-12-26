package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BusyAlertDialog is a danger AlertDialog as the app's own render theirs: while
// Pending, Cancel and the X still close it, and Confirm takes no presses and is
// labelled by confirm, which may say what is running. o.Confirm is not used.
func BusyAlertDialog(open *ui.Signal[bool], confirm func() string, o AlertOptions) {
	pending := func() bool { return o.Pending != nil && o.Pending() }
	cancel := func() { open.Set(false) }
	ui.Show(open.Get, func() {
		ui.Overlay(func() {
			back := ui.Column().Style(
				s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center), s.Background(Backdrop),
				ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}),
				s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
			).Modal()
			back.Children(func() {
				panel := ui.Column().Role(ui.RoleAlertDialog)
				dialogPanel(panel, o.Width, o.Title)
				panel.Children(func() {
					closeAt(o.Close, cancel)
					ui.Box().Style(
						s.Width(Space10), s.Height(Space10), s.Radius(RadiusCard), s.Background(StatusDanger.soft()),
						s.Align(s.Center), s.Justify(s.Center), s.AlignSelf(s.Start), s.MarginBottom(Space3),
					).Children(func() { Icon(StatusDanger.icon(), Space5, StatusDanger.text()) })
					heading(o.Title)
					dialogBody(func() { ui.Text(o.Body) }).Style(s.Padding(Space2+3, 0, 3, 0))
					dialogFooter(func() {
						Button(Tertiary, ButtonMd, "", o.Cancel, cancel)
						ui.DynamicOn(confirm, func(label string) {
							b := Button(Destructive, ButtonMd, "", label, func() {
								if !pending() {
									o.OnConfirm()
								}
							})
							b.AccessDisabled(pending).Style(s.When(pending, s.Opacity(.5)))
						})
					})
				})
			})
		})
	})
}
