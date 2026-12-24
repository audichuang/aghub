package app

import (
	"errors"
	"net/url"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// View is the window's content.
func (m *Model) View() {
	c := ui.Current()
	kit.Themes(c)
	m.post = c.Post
	// Not while the view is being made: loading writes the state it reads.
	c.Post(m.load)

	// The detail follows whatever skill the panel is showing.
	ui.Watch(m.activePath, func(path, _ string) {
		if path != m.detailPath {
			m.loadDetail(path)
		}
	})

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		s.TextColor(kit.Foreground), s.FontSize(kit.TextSm),
	).Children(func() {
		ui.DynamicOn(func() bool { m.version.Get(); return m.offline != nil }, func(offline bool) {
			if offline {
				m.connectionError()
				return
			}
			m.frame()
		})
	})
}

// frame is the overlay title bar over the sidebar and the page.
func (m *Model) frame() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(kit.SurfaceSecondary)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(32), s.NoShrink(true), s.Align(s.Center), s.PaddingLeft(kit.Space3),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
		).Children(func() {
			// macOS draws its traffic lights here; elsewhere the system's
			// window buttons sit at the right end.
			if runtime.GOOS != "darwin" {
				kit.Line("aghub", kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
			}
		})
		ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
			m.sidebar()
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
				ui.DynamicOn(func() bool { m.version.Get(); return m.ready }, func(ready bool) {
					if !ready {
						kit.Centered().Children(func() { kit.Spinner(32) })
						return
					}
					m.skillsPage()
				})
			})
		})
	})
}

var navItems = []struct{ key, icon string }{
	{"mcpServers", "Server"},
	{"inferenceProviders", "Key"},
	{"skills", "BookOpen"},
	{"coverage", "TableCells"},
	{"skillsSh", "SquaresPlus"},
	{"subAgents", "CpuChip"},
	{"claudeCodePlugins", "PuzzlePiece"},
}

func (m *Model) sidebar() {
	open := ui.NewSignal(true)
	ui.Column().Role(ui.RoleNavigation).Style(
		s.Width(240), s.NoShrink(true), s.Padding(kit.Space3), s.Align(s.Stretch),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		m.connectionSwitcher()
		ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Stretch), s.MarginTop(kit.Space2)).Children(func() {
			for _, item := range navItems {
				// Only the skills page is ported; the rest show as they will.
				navItem(m.t.T(item.key), item.icon, item.key == "skills")
			}
		})
		// The project list is the React app's own store, not the API's, so
		// only its header is ported.
		ui.Row().Style(s.MarginTop(kit.Space4), s.Padding(kit.Space2, kit.Space3), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			head := ui.ButtonBase().Style(s.Gap(kit.Space2), s.Height(20), s.Align(s.Center))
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
			kit.IconButton("Plus", 12, 20, kit.Muted, m.t.T("addProject"), nil).Style(s.Radius(4))
		})
		ui.Spacer()
		navItem(m.t.T("settings"), "Cog6Tooth", false)
	})
}

func navItem(label, icon string, active bool) {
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
	el.Label(label).Selected(active).Children(func() {
		kit.Icon(icon, 16, color)
		kit.Line(label, kit.TextSm, kit.LineSm, color).Style(s.FontWeight(weight))
	})
}

func (m *Model) connectionSwitcher() {
	label := m.t.T("connLocal")
	ui.ButtonBase().Style(
		s.Height(36), s.PaddingLeft(kit.Space4), s.PaddingRight(kit.Space3_5), s.Gap(kit.Space2), s.Radius(kit.RadiusCard),
		s.Background(kit.Default), s.Align(s.Center), s.Justify(s.Start),
	).Label(m.t.T("connSwitcherLabel")).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(kit.Success))
		kit.Line(label, kit.TextSm, kit.LineSm, kit.AccentSoftForeground).Style(s.FontWeight(s.Medium), s.Grow(1))
		kit.Icon("ChevronUpDown", 16, kit.Muted)
	})
}

// reason drops the method and URL net/http puts around why nothing answered.
func reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}

// connectionError is what shows while no aghub-api answers.
func (m *Model) connectionError() {
	ui.Column().DragWindow().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.PaddingX(kit.Space6), s.Background(kit.Background),
	).Children(func() {
		errorCard(m.t.T("connStatusError"), m.t.T("connErrorTitle", "label", m.t.T("connLocal")), reason(m.offline), func() {
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("connRetry"), m.load)
		})
	})
}

// errorCard is the React app's connection error card, used for every failure.
func errorCard(kind, title, why string, actions func()) {
	ui.Column().Role(ui.RoleAlert).Style(
		s.Width(576), s.MaxWidth(s.Fill), s.Align(s.Stretch), s.NoShrink(true), s.Padding(kit.Space5), s.Radius(kit.Radius),
		s.Background(kit.Surface), s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.3)), s.Shadow(kit.ShadowSm),
	).Children(func() {
		kit.Text(strings.ToUpper(kind), kit.TextXS, kit.LineXS, kit.Danger).Style(s.FontWeight(s.Medium))
		kit.Text(title, kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold), s.MarginTop(kit.Space1))
		kit.Text(why, kit.TextSm, 24, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
		ui.Row().Style(
			s.MarginTop(kit.Space5), s.PaddingTop(kit.Space4), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
		).Children(actions)
	})
}
