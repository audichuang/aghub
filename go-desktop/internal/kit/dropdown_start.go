package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DropdownStart is Dropdown with one titled section whose menu opens at the
// trigger's start, minWidth to maxWidth wide, as React Aria places it.
func DropdownStart(trigger ui.Element, header string, items []MenuItem, minWidth, maxWidth float32) {
	menu := trigger.MenuBase(ui.NewSignal(false))
	menu.Popup(func(panel ui.Element) {
		popoverLook(panel)
		panel.Style(s.MinWidth(minWidth), s.MaxWidth(maxWidth))
		ui.Column().Role(ui.RoleGroup).Label(header).Style(s.Align(s.Stretch)).Children(func() {
			menuHeader(MenuItem{Header: header})
			for _, item := range items {
				menuRow(menu, item)
			}
		})
	}, ui.Placement{Align: s.Start, Offset: 8, EdgeMargin: 12})
}
