package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// EmptyTable is a Table while it has no rows: a browser then shares the width
// out in proportion to the titles, where Table's columns fit its cells. body
// shows under the header.
func EmptyTable(label string, columns []Column, body func()) ui.Element {
	table := ui.Column().Style(
		s.Padding(0, Space1, Space1, Space1), s.Radius(20), s.Background(SurfaceSecondary), s.Align(s.Stretch),
	).Role(ui.RoleTable).Label(label)
	table.Children(func() {
		ui.Row().Style(s.Height(36), s.Align(s.Center)).Role(ui.RoleRow).Children(func() {
			for i, col := range columns {
				head := ui.Column().Style(s.PaddingX(Space4), s.Justify(s.Center), s.Height(Space4)).Role(ui.RoleColumnHeader).Label(col.Title)
				if i < len(columns)-1 {
					head.Style(s.BorderWidth(0, 1, 0, 0), s.BorderColor(Separator))
				}
				if !col.HideTitle {
					head.Children(func() { Line(col.Title, TextXS, LineXS, Muted).Style(s.FontWeight(s.Medium)) })
				}
				width, _ := head.MeasureWithin(1e30, 1e30)
				head.Style(s.Grow(width), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
			}
		})
		body()
	})
	return table
}
