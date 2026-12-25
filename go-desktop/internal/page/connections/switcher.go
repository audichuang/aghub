package connections

// components/connection-switcher.tsx.

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// Tailwind's animate-pulse.
const pulsePeriod = 2 * time.Second

func pulseAt(x float32) float32 {
	if x < .5 {
		return 1 - x
	}
	return x
}

var statusColors = map[string]s.Color{
	"idle": kit.Muted, "connecting": kit.Warning, "connected": kit.Success, "error": kit.Danger,
}

func statusDot(status string) {
	dot := ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(statusColors[status]), s.NoShrink(true))
	if status == "connecting" {
		pulse := ui.Loop(pulsePeriod, ui.Linear)
		dot.Style(s.Opacity(func() float32 { return pulseAt(pulse.Get()) }))
	}
}

// Switcher is the button at the top of the sidebar. It is remade only when what
// it shows changes, or an open menu would close whenever any query answered.
func (m *Manager) Switcher() {
	kit.DynamicOn(func() string {
		status := m.Status()
		parts := []string{status, strconv.FormatBool(m.disconnecting), m.e.Connection}
		for _, c := range m.e.Connections() {
			parts = append(parts, c.ID, c.Label)
		}
		return m.key(parts...)
	}, func(string) { ui.Untrack(func() bool { m.switcher(); return true }) })
}

func (m *Manager) switcher() {
	t, active, status := m.e.T, m.e.Connection, m.Status()
	current := m.label(m.Active())
	items := []kit.MenuItem{{Header: t.T("connSelectConnection")}}
	for _, c := range m.e.Connections() {
		on, dot := c.ID == active, "idle"
		if on {
			dot = status
		}
		items = append(items, kit.MenuItem{
			Label: m.label(c), Checked: func() bool { return on }, Leading: func() { statusDot(dot) },
			OnClick: func() { m.SetActive(c.ID) },
		})
	}
	items = append(items, kit.MenuItem{Separator: true})
	if active != local {
		label := t.T("connDisconnect")
		if m.disconnecting {
			label = t.T("connDisconnecting")
		}
		items = append(items, kit.MenuItem{Label: label, Icon: "ArrowLeftStartOnRectangle", Danger: true, Disabled: m.disconnecting, OnClick: m.Disconnect},
			kit.MenuItem{Separator: true})
	}
	items = append(items, kit.MenuItem{Label: t.T("connManageConnections"), Icon: "Cog6Tooth", OnClick: m.Manage})

	button := ui.ButtonBase().Style(
		s.Height(36), s.PaddingLeft(kit.Space4), s.PaddingRight(kit.Space3_5), s.Gap(kit.Space2), s.Radius(kit.RadiusCard),
		s.Background(kit.Default), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
	).Label(t.T("connSwitcherLabel")).Value(current)
	button.Children(func() {
		statusDot(status)
		kit.Line(current, kit.TextSm, kit.LineSm, kit.AccentSoftForeground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
		kit.Icon("ChevronUpDown", 16, kit.Muted)
	})
	kit.Dropdown(button, items, 216)
}

// Manage opens the dialog managing the remotes.
func (m *Manager) Manage() { m.dialog.show() }
