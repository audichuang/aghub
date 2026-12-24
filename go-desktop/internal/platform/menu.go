package platform

import (
	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

// appMenu is src/lib/menu.ts.
func appMenu(t i18n.Table, navigate func(string)) *mygo.Menu {
	label := func(key string) string { return t.T("menu." + key) }
	role := func(r mygo.MenuRole, key string) *mygo.MenuItem {
		return &mygo.MenuItem{Role: r, Label: label(key)}
	}
	page := func(key, accelerator, route string) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label(key), Accelerator: accelerator,
			Click: func(*mygo.MenuItem, *mygo.Window) { navigate(route) }}
	}
	menu := func(key string, items ...*mygo.MenuItem) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label(key), Submenu: items}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		menu("app",
			page("about", "", "/settings?tab=application"),
			mygo.Separator(),
			page("settings", "CmdOrCtrl+,", "/settings"),
			mygo.Separator(),
			role(mygo.RoleServices, "services"),
			mygo.Separator(),
			role(mygo.RoleHide, "hide"),
			role(mygo.RoleHideOthers, "hideOthers"),
			role(mygo.RoleUnhide, "showAll"),
			mygo.Separator(),
			role(mygo.RoleQuit, "quit"),
		),
		menu("agent",
			page("discoverSkills", "CmdOrCtrl+D", "/skills-sh"),
			// Before Minimize, which has the same key, so this one gets it.
			page("manageMcp", "CmdOrCtrl+M", "/mcp"),
		),
		menu("edit",
			role(mygo.RoleUndo, "undo"),
			role(mygo.RoleRedo, "redo"),
			mygo.Separator(),
			role(mygo.RoleCut, "cut"),
			role(mygo.RoleCopy, "copy"),
			role(mygo.RolePaste, "paste"),
			role(mygo.RoleSelectAll, "selectAll"),
			mygo.Separator(),
			// The React app emits an event nothing listens to.
			&mygo.MenuItem{Label: label("search"), Accelerator: "CmdOrCtrl+F"},
		),
		menu("control",
			role(mygo.RoleClose, "close"),
			mygo.Separator(),
			role(mygo.RoleMinimize, "minimize"),
			role(mygo.RoleZoom, "zoom"),
			role(mygo.RoleToggleFullScreen, "toggleFullscreen"),
		),
	})
}
