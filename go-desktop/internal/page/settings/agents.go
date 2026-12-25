package settings

import (
	"cmp"
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func (v *view) agents() {
	phase := func() int {
		a := v.e.Agents()
		switch {
		case a.Loaded:
			return 1
		case a.Err != nil:
			return 2
		}
		return 0
	}
	kit.DynamicOn(phase, func(phase int) {
		switch phase {
		case 0:
			spinner(128)
		case 2:
			v.failed(v.e.Agents().Err.Error(), v.e.RetryAgents)
		default:
			v.agentList()
		}
	})
}

// filterAgents lists the detected agents matching search and filter (0 all, 1
// enabled, 2 disabled), the enabled ones first.
func filterAgents(all []logic.AvailableAgent, search string, filter int) []logic.AvailableAgent {
	lower := strings.ToLower(search)
	var out []logic.AvailableAgent
	for _, a := range all {
		switch {
		case !a.Availability.IsAvailable,
			strings.TrimSpace(search) != "" && !strings.Contains(strings.ToLower(a.DisplayName), lower) && !strings.Contains(strings.ToLower(a.ID), lower),
			filter == 1 && a.IsDisabled, filter == 2 && !a.IsDisabled:
			continue
		}
		out = append(out, a)
	}
	rank := func(a logic.AvailableAgent) int {
		if a.IsDisabled {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(out, func(a, b logic.AvailableAgent) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

func (v *view) agentList() {
	t := v.e.T
	search := ui.NewSignal("")
	filter := ui.NewSignal(0)
	// The one agent whose switch is being saved.
	updating := ui.NewSignal("")
	ids := func() []string {
		var out []string
		for _, a := range filterAgents(v.e.Agents().List, search.Get(), filter.Get()) {
			out = append(out, a.ID)
		}
		return out
	}

	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Width(256)).Children(func() { kit.SearchField(search, t.T("searchAgents")) })
			kit.ToggleGroupSurface(filter, t.T("agentManagement"), []kit.ToggleItem{
				{Label: t.T("all")}, {Label: t.T("enabled")}, {Label: t.T("disabled")},
			}).Style(s.AlignSelf(s.Center))
		})
		// React's "transparent" card: no shadow.
		card().Style(s.Shadow(s.BoxShadow{})).Children(func() {
			kit.DynamicOn(func() bool { return len(ids()) == 0 }, func(empty bool) {
				if empty {
					v.noAgents(func() bool { return search.Get() != "" || filter.Get() != 0 })
					return
				}
				ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(kit.Space3)).Children(func() {
					ui.For(ids, func(id string) string { return id }, func(id string) { v.agentCard(id, updating) })
				})
			})
		})
	})
}

func (v *view) noAgents(filtered func() bool) {
	t := v.e.T
	ui.Column().Style(s.PaddingY(kit.Space12+kit.Space4), s.Align(s.Center)).Children(func() {
		kit.Icon("UserGroup", kit.Space12, kit.Muted).Style(s.MarginBottom(kit.Space4))
		kit.DynamicOn(filtered, func(filtered bool) {
			title, help := t.T("noAgentsAvailable"), t.T("noAgentsDescription")
			if filtered {
				title, help = t.T("noAgentsMatch"), t.T("adjustFiltersDescription")
			}
			kit.Text(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			kit.Text(help, kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space1), s.MaxWidth(384), s.TextAlign(s.Center))
		})
	})
}

func (v *view) agentCard(id string, updating *ui.Signal[string]) {
	t := v.e.T
	agent := func() logic.AvailableAgent {
		list := v.e.Agents().List
		if i := slices.IndexFunc(list, func(a logic.AvailableAgent) bool { return a.ID == id }); i >= 0 {
			return list[i]
		}
		return logic.AvailableAgent{}
	}
	first := ui.Untrack(agent)

	var sources, supports []string
	if first.Availability.HasGlobalDirectory {
		sources = append(sources, t.T("globalConfig"))
	}
	if first.Availability.HasCLI {
		sources = append(sources, t.T("cli"))
	}
	if logic.SupportsSkill(first.AgentInfo) {
		supports = append(supports, t.T("skills"))
	}
	if logic.SupportsMcp(first.AgentInfo) {
		supports = append(supports, t.T("mcpServers"))
	}
	if logic.SupportsSubAgent(first.AgentInfo) {
		supports = append(supports, t.T("subAgents"))
	}
	about := first.DisplayName
	if len(supports) > 0 {
		about += "\n" + t.T("supports") + ": " + strings.Join(supports, ", ")
	}

	row := ui.Row().Style(
		s.Gap(kit.Space3), s.Align(s.Center), s.Padding(kit.Space4), s.Radius(kit.RadiusCard),
		s.Background(kit.Surface), s.Shadow(kit.SurfaceShadow), s.MinWidth(s.Px(0)),
	)
	row.Tooltip(about)
	row.Children(func() {
		page.AgentIcon(id, first.DisplayName, page.IconLG, true)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
			kit.Text(first.DisplayName, kit.TextSm, 24, kit.Foreground).Style(s.FontWeight(s.Medium))
			if len(sources) > 0 {
				kit.Text(t.T("detectedVia", "sources", strings.Join(sources, " / ")), kit.TextSm, kit.LineSm, kit.Muted)
			}
		})
		on := ui.NewSignal(!first.IsDisabled)
		ui.Watch(func() bool { return !agent().IsDisabled }, func(enabled, _ bool) { on.Set(enabled) })
		toggle := kit.Switch(on, "").Label(t.T("toggleAgent", "name", first.DisplayName))
		toggle.Style(s.AlignSelf(s.Center))
		toggle.Tooltip(func() string {
			if agent().IsDisabled {
				return t.T("enableAgentTooltip", "name", first.DisplayName)
			}
			return t.T("disableAgentTooltip", "name", first.DisplayName)
		})
		toggle.Disabled(func() bool { return updating.Get() == id })
		toggle.OnChange(func() {
			// React's switch shows what is saved, not what was asked for, until
			// the server has answered.
			wanted := on.Peek()
			on.Set(!wanted)
			v.toggleAgent(id, !wanted, on, updating)
		})
	})
}

func (v *view) toggleAgent(id string, disabled bool, on *ui.Signal[bool], updating *ui.Signal[string]) {
	updating.Set(id)
	// Read here: the connection may change while the request runs.
	connection := v.e.Connection
	v.run(func(ctx context.Context) error {
		return logic.SetAgentDisabled(v.e.Store.DisabledAgentsSource(ctx, v.e.API, connection, nil, nil), id, disabled)
	}, func(err error) {
		updating.Set("")
		if err != nil {
			v.toast(kit.StatusDanger, v.e.T.T("unknownError"), err.Error())
			return
		}
		on.Set(!disabled)
		v.e.Queries.AgentsToggled(connection)
	})
}
