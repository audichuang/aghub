package mcp

// components/mcp-list.tsx.

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// list is page.McpList with the 4px HeroUI leaves between rows, which the shared
// one lacks.
func (v *view) list() {
	c := ui.Current()
	groups, starred := v.shown(), v.stars.State().Data
	if len(groups) == 0 {
		kit.Text(v.e.T.T("noServersMatch"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Padding(kit.Space6, kit.Space3), s.TextAlign(s.Center))
		return
	}
	keys := make([]string, len(groups))
	for i, g := range groups {
		keys[i] = g.Key
	}
	ui.Column().Style(s.Padding(kit.Space2), s.Gap(kit.Space1), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		for _, g := range groups {
			first := g.Items[0]
			page.ListItem(first.Name, func() bool { return slices.Contains(v.marked(), g.Key) },
				func() { v.click(g.Key, keys, c.Modifiers()) }, func() {
					ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true)).Children(func() {
						icon := "GlobeAlt"
						if first.Transport.Type == "stdio" {
							icon = "CommandLine"
						}
						kit.Icon(icon, 16, kit.Foreground)
						if slices.Contains(starred, g.Key) {
							kit.Icon("Star", 10, kit.Warning).Style(s.Position(s.Absolute), s.Left(-kit.Space1), s.Bottom(-kit.Space1))
						}
					})
					kit.Line(first.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
					agents := make([]string, len(g.Items))
					for i, m := range g.Items {
						agents[i] = deref(m.Agent)
					}
					page.AgentIcons(v.e.Agents(), agents)
				}).Key(g.Key)
		}
	})
}
