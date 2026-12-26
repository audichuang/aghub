package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// AlertContent is AlertDialog with a body of its own, as the delete of one
// location has a box under its warning.
func AlertContent(open *ui.Signal[bool], o AlertOptions, pendingLabel string, body func()) {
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
					if o.Close != "" {
						closeAt(o.Close, cancel)
					}
					if o.Danger {
						ui.Box().Style(
							s.Width(Space10), s.Height(Space10), s.Radius(RadiusCard), s.Background(StatusDanger.soft()),
							s.Align(s.Center), s.Justify(s.Center), s.AlignSelf(s.Start), s.MarginBottom(Space3),
						).Children(func() { Icon(StatusDanger.icon(), Space5, StatusDanger.text()) })
					}
					heading(o.Title)
					dialogBody(body).Style(s.Padding(Space2+3, 0, 3, 0))
					dialogFooter(func() {
						Button(Tertiary, ButtonMd, "", o.Cancel, cancel).Disabled(pending)
						v := Primary
						if o.Danger {
							v = Destructive
						}
						PendingLabelButton(v, ButtonMd, o.Confirm, pendingLabel, pending, o.OnConfirm)
					})
				})
			})
		})
	})
}

// PendingLabelButton is a Button that shows a spinner beside busy, what it is
// doing, and takes no presses while pending is true.
func PendingLabelButton(v Variant, height float32, label, busy string, pending func() bool, click func()) ui.Element {
	_, _, fg := v.colors()
	b := buttonShell(v, height).Label(label)
	b.AccessDisabled(pending).Style(s.When(pending, s.Opacity(.5)))
	b.OnClick(func() {
		if !pending() {
			click()
		}
	})
	b.Children(func() {
		ui.Show(pending, func() {
			SpinnerColor(16, fg)
			Line(busy, TextSm, LineSm, fg).Style(s.FontWeight(s.Medium))
		}, func() { buttonContent(v, height, -Space0_5, "", label) })
	})
	return b
}
