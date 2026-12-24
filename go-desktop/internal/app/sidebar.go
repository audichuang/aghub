package app

// components/app-sidebar.tsx, connection-switcher.tsx and project-list.tsx.

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
)

var sidebarIcons = map[string]string{
	"mcp": "Server", "inferenceProviders": "Key", "skills": "BookOpen", "coverage": "TableCells",
	"skillsSh": "SquaresPlus", "subAgents": "CpuChip", "plugins": "PuzzlePiece",
}

func (m *Model) sidebar() {
	e := m.env
	open := ui.NewSignal(true)
	adding := ui.NewSignal(false)
	project.CreateDialog(e, adding)
	ui.Column().Role(ui.RoleNavigation).Style(
		s.Width(240), s.NoShrink(true), s.Padding(kit.Space3), s.Align(s.Stretch),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		// Each part is remade only when what it shows changes, or an open
		// menu would close whenever any query answered.
		connections := func() string {
			m.version.Get()
			var key strings.Builder
			for _, c := range e.Connections() {
				key.WriteString(c.ID + "\x00" + c.Label + "\n")
			}
			return key.String()
		}
		ui.DynamicOn(connections, func(string) { m.connectionSwitcher() })

		nav := func() string {
			m.version.Get()
			key := e.Router.Path()
			items, _ := e.Sidebar()
			for _, item := range logic.ResolveSidebarItems(items) {
				if item.Visible {
					key += "\n" + item.ID
				}
			}
			return key
		}
		ui.DynamicOn(nav, func(key string) {
			path, ids, _ := strings.Cut(key, "\n")
			ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Stretch), s.MarginTop(kit.Space2)).Children(func() {
				for _, id := range strings.Split(ids, "\n") {
					i := slices.IndexFunc(logic.SidebarEntries, func(x logic.SidebarEntry) bool { return x.ID == id })
					if i < 0 {
						continue
					}
					item := logic.SidebarEntries[i]
					m.navItem(m.t.T(item.LabelKey), sidebarIcons[id], item.Href, logic.IsSidebarHrefActive(path, item.Href))
				}
			})
		})

		m.projectList(open, adding)
		ui.Spacer()
		settings := func() bool { return logic.IsSidebarHrefActive(e.Router.Path(), "/settings") }
		ui.DynamicOn(settings, func(active bool) { m.navItem(m.t.T("settings"), "Cog6Tooth", "/settings", active) })
	})
}

func (m *Model) navItem(label, icon, href string, active bool) {
	color, weight, bg := kit.Muted, s.Regular, s.Transparent
	if active {
		color, weight, bg = kit.Foreground, s.Medium, kit.Surface
	}
	el := ui.ButtonBase().Style(
		s.Height(32), s.PaddingX(kit.Space2_5), s.Gap(kit.Space2_5), s.Radius(kit.RadiusSm), s.Background(bg),
		s.Justify(s.Start), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Checked(s.Background(kit.Surface), s.TextColor(kit.Foreground)),
	)
	if !active {
		el.Style(s.Hover(s.Background(kit.Default)))
	}
	el.Label(label).Selected(active).OnClick(func() { m.env.Go(href) }).Children(func() {
		kit.Icon(icon, 16, color)
		kit.Line(label, kit.TextSm, kit.LineSm, color).Style(s.FontWeight(weight))
	})
}

// notPorted answers a menu item whose dialog is still to be ported.
func (m *Model) notPorted() {
	m.env.Toast(kit.ToastOptions{Status: kit.StatusWarning, Title: "Not ported yet"})
}

func (m *Model) connectionSwitcher() {
	connections := ui.Untrack(m.env.Connections)
	active := m.env.Connection
	label := func(c logic.Connection) string {
		if c.ID == logic.LocalConnectionID {
			return m.t.T("connLocal")
		}
		return c.Label
	}
	// Only this machine can be active until switching is ported, and it is
	// connected for as long as the frame shows.
	dot := func(on bool) {
		color := kit.Muted
		if on {
			color = kit.Success
		}
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(color), s.NoShrink(true))
	}
	current := m.t.T("connLocal")
	items := []kit.MenuItem{{Header: m.t.T("connSelectConnection")}}
	for _, c := range connections {
		on := c.ID == active
		item := kit.MenuItem{Label: label(c), Checked: func() bool { return on }, Leading: func() { dot(on) }}
		if on {
			current = item.Label
		} else {
			item.OnClick = m.notPorted
		}
		items = append(items, item)
	}
	items = append(items, kit.MenuItem{Separator: true},
		kit.MenuItem{Label: m.t.T("connManageConnections"), Icon: "Cog6Tooth", OnClick: m.notPorted})

	button := ui.ButtonBase().Style(
		s.Height(36), s.PaddingLeft(kit.Space4), s.PaddingRight(kit.Space3_5), s.Gap(kit.Space2), s.Radius(kit.RadiusCard),
		s.Background(kit.Default), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
	).Label(m.t.T("connSwitcherLabel"))
	button.Children(func() {
		dot(true)
		kit.Line(current, kit.TextSm, kit.LineSm, kit.AccentSoftForeground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
		kit.Icon("ChevronUpDown", 16, kit.Muted)
	})
	kit.Dropdown(button, items, 216)
}

func (m *Model) projectList(open, adding *ui.Signal[bool]) {
	e := m.env
	ui.Row().Style(s.MarginTop(kit.Space4), s.Padding(kit.Space2, kit.Space3), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		head := ui.ButtonBase().Style(s.Gap(kit.Space2), s.Height(20), s.Grow(1), s.Align(s.Center), s.Justify(s.Start))
		head.OnClick(func() { open.Set(!open.Peek()) }).Label(m.t.T("projects")).Children(func() {
			kit.Line(strings.ToUpper(m.t.T("projects")), kit.TextXS, kit.LineXS, kit.Muted).
				Style(s.FontWeight(s.Medium), s.LetterSpacing(0.3))
			ui.DynamicOn(open.Get, func(open bool) {
				if open {
					kit.Icon("ChevronUp", 12, kit.Muted)
				} else {
					kit.Icon("ChevronDown", 12, kit.Muted)
				}
			})
		})
		kit.IconButton("Plus", 12, 20, kit.Muted, m.t.T("addProject"), func() { adding.Set(true) }).Style(s.Radius(4))
	})
	shown := func() string {
		m.version.Get()
		if !open.Get() {
			return ""
		}
		key := e.Router.Path()
		for _, p := range e.Projects() {
			key += "\n" + p.ID + "\x00" + p.Name
		}
		return key
	}
	ui.DynamicOn(shown, func(key string) {
		if key == "" {
			return
		}
		path, _, _ := strings.Cut(key, "\n")
		ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Stretch)).Children(func() {
			for _, p := range ui.Untrack(e.Projects) {
				m.projectItem(p, path == "/projects/"+p.ID)
			}
		})
	})
}

func (m *Model) projectItem(p logic.Project, active bool) {
	row := ui.Column().Style(s.Align(s.Stretch)).Group()
	row.Children(func() {
		m.navItem(p.Name, "Folder", "/projects/"+p.ID, active)
		ui.Box().Style(s.Position(s.Absolute), s.Right(6), s.Top(0)).Children(func() {
			dots := ui.ButtonBase().Style(
				s.Width(32), s.Height(32), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(kit.Default)), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)),
			).Label(m.t.T("actions"))
			dots.Children(func() { kit.Icon("EllipsisVertical", 16, kit.Muted) })
			kit.Dropdown(dots, []kit.MenuItem{{Label: m.t.T("remove"), Danger: true, OnClick: func() { m.removeProject(p.ID) }}})
		})
	}).Key(p.ID)
}

func (m *Model) removeProject(id string) {
	e := m.env
	if err := e.Store.RemoveProject(e.Connection, id); err != nil {
		e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: err.Error()})
		return
	}
	e.Queries.ProjectsChanged(e.Connection)
}
