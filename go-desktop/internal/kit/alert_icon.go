package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// IconAlertDialog is a danger AlertDialog with an icon of its own in the
// circle, "" for the danger one, whose Confirm is labelled by confirm: while
// Pending it may say what is running, after the spinner. o.Confirm is not used.
func IconAlertDialog(open *ui.Signal[bool], icon string, confirm func() string, o AlertOptions) {
	if icon == "" {
		icon = StatusDanger.icon()
	}
	pending := func() bool { return o.Pending != nil && o.Pending() }
	cancel := func() {
		if !pending() {
			open.Set(false)
		}
	}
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
					).Children(func() { Icon(icon, Space5, StatusDanger.text()) })
					heading(o.Title)
					dialogBody(func() { ui.Text(o.Body) }).Style(s.Padding(Space2+3, 0, 3, 0))
					dialogFooter(func() {
						Button(Tertiary, ButtonMd, "", o.Cancel, cancel).Disabled(pending)
						ui.DynamicOn(confirm, func(label string) {
							b := buttonShell(Destructive, ButtonMd).Label(label)
							b.AccessDisabled(pending).Style(s.When(pending, s.Opacity(.5)))
							b.OnClick(func() {
								if !pending() {
									o.OnConfirm()
								}
							})
							b.Children(func() {
								ui.Show(pending, func() {
									_, _, fg := Destructive.colors()
									SpinnerColor(16, fg).Style(s.MarginRight(Space2))
								})
								buttonContent(Destructive, ButtonMd, -Space0_5, "", label)
							})
						})
					})
				})
			})
		})
	})
}
