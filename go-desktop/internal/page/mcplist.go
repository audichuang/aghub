package page

// components/mcp-list.tsx: servers merged by what they run.

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// McpGroup is the servers that run the same thing, one per agent that has it.
type McpGroup struct {
	Key   string
	Items []api.McpResponse
}

// GroupMcps drops the servers of agents that are not usable and merges the rest
// by what they run, in order of first appearance.
func GroupMcps(mcps []api.McpResponse, usable func(string) bool) []McpGroup {
	var out []McpGroup
	at := map[string]int{}
	for _, m := range mcps {
		if agent := text(m.Agent); agent != "" && !usable(agent) {
			continue
		}
		key := logic.McpMergeKey(m.Transport)
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, McpGroup{Key: key})
		}
		out[i].Items = append(out[i].Items, m)
	}
	return out
}

// ShownMcps is the list as it shows: what the query keeps, starred first.
//
// shortcut: Fuse ranks what it finds by score and this keeps the list's order;
// port the score to logic when the MCP page needs the same order.
func ShownMcps(groups []McpGroup, query string, starred []string) []McpGroup {
	var out []McpGroup
	for _, g := range groups {
		rows := make([]logic.McpRow, len(g.Items))
		for i, m := range g.Items {
			rows[i] = logic.McpRow{Name: m.Name, Agent: text(m.Agent)}
			if m.Source != nil {
				rows[i].Source = string(*m.Source)
			}
		}
		if logic.McpGroupMatches(query, rows) {
			out = append(out, g)
		}
	}
	slices.SortStableFunc(out, func(a, b McpGroup) int {
		x, y := slices.Contains(starred, a.Key), slices.Contains(starred, b.Key)
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	})
	return out
}

// McpList makes a row for each group, or says that nothing matches. Selected
// is followed; click gets the keys in the order shown. The caller scrolls.
func McpList(t i18n.Table, a Agents, groups []McpGroup, starred []string, selected func(key string) bool, click func(key string, ordered []string)) {
	if len(groups) == 0 {
		kit.Text(t.T("noServersMatch"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Padding(kit.Space6, kit.Space3), s.TextAlign(s.Center))
		return
	}
	keys := make([]string, len(groups))
	for i, g := range groups {
		keys[i] = g.Key
	}
	ui.Column().Style(s.Padding(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		for _, g := range groups {
			first := g.Items[0]
			ListItem(first.Name, func() bool { return selected(g.Key) }, func() { click(g.Key, keys) }, func() {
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
				var agents []string
				for _, m := range g.Items {
					agents = append(agents, text(m.Agent))
				}
				AgentIcons(a, agents)
			}).Key(g.Key)
		}
	})
}
