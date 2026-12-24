package plugins

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// errorState is kit.ErrorState with the details in the middle of the box, as
// components/ui/error-boundary.tsx has them; the kit's sit at its start.
// Delete it once the kit's do.
func errorState(labels kit.ErrorLabels, message string, retry func()) {
	open := ui.NewSignal(false)
	ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.Justify(s.Center)).Role(ui.RoleAlert).Label(labels.Title).Children(func() {
		kit.Empty("", labels.Title, labels.Description, func() {
			kit.Button(kit.Outline, kit.ButtonSm, "", labels.Retry, retry)
			ui.Row().Style(s.MarginTop(kit.Space2), s.AlignSelf(s.Stretch), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MaxWidth(448), s.Align(s.Start)).Children(func() {
					fold := ui.CollapsibleBase(open)
					fold.Trigger.Style(s.Cursor(s.CursorPointer), s.Margin(kit.Space1_5, 0, kit.Space0_5, 0)).Label(labels.Details)
					fold.Trigger.Children(func() { kit.Line(labels.Details, kit.TextXS, kit.LineXS, kit.Muted) })
					fold.Panel(func(panel ui.Element) {
						panel.Style(s.PaddingTop(kit.Space1))
						kit.Text(message, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
					})
				})
			})
		})
	})
}
