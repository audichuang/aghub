package mcp

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// errorCard is components/ui/error-boundary.tsx.
//
// shortcut: a copy of kit.ErrorState, which puts the details at the card's left
// edge instead of in a centered column; delete this once that is fixed there.
func errorCard(labels kit.ErrorLabels, message string, retry func()) {
	open := ui.NewSignal(false)
	wrap := ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.Justify(s.Center)).Role(ui.RoleAlert).Label(labels.Title)
	wrap.Children(func() {
		kit.Empty("", labels.Title, labels.Description, func() {
			kit.Button(kit.Outline, kit.ButtonSm, "", labels.Retry, retry)
			ui.Row().Style(s.MarginTop(kit.Space2), s.AlignSelf(s.Stretch), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.MaxWidth(448), s.Align(s.Start)).Children(func() {
					fold := ui.CollapsibleBase(open)
					// The browser stands this small line at the foot of a 24px one.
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
