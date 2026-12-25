package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// loadFailed stands for the whole page: an empty list beside an update banner
// would read as "no skills installed".
func (m *Model) loadFailed() {
	kit.Centered().Style(s.PaddingX(kit.Space6)).Children(func() {
		ui.Dynamic(func() {
			m.version.Get()
			if err := m.fatal(); err != nil {
				page.ErrorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), page.Reason(err), func() {
					kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), m.refresh)
				})
			}
		})
	})
}

func (m *Model) skillsColumns() {
	ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		m.listColumn()
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(m.panel)
	})
}

func (m *Model) listColumn() {
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		ui.Column().Style(s.PaddingX(kit.Space3), s.PaddingTop(kit.Space3), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(m.filters)
		})
		m.searchHeader()
		ui.Dynamic(m.statusStrip)
		ui.Dynamic(m.tagRow)
		m.skillList()
		m.floatingBar()
	})
}

type agentCount struct {
	id, name string
	count    int
}

// agentCounts is the agent filter's rows: distinct skills per usable agent,
// most first. The selected agent stays even with none left.
func (m *Model) agentCounts(selected string) (rows []agentCount, total int) {
	names := map[string]map[string]bool{}
	all := map[string]bool{}
	for _, sk := range m.skills {
		agent := deref(sk.Agent)
		if !m.agents.Usable(agent) {
			continue
		}
		if names[agent] == nil {
			names[agent] = map[string]bool{}
		}
		names[agent][sk.Name] = true
		all[sk.Name] = true
	}
	if selected != "" && names[selected] == nil {
		names[selected] = map[string]bool{}
	}
	for id, set := range names {
		rows = append(rows, agentCount{id, m.agents.Name(id), len(set)})
	}
	slices.SortFunc(rows, func(a, b agentCount) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return compareNames(a.name, b.name)
	})
	return rows, len(all)
}

// filters is the scope select, the agent select and the cost of the listing.
func (m *Model) filters() {
	m.version.Get()
	selected := m.agent.Get()
	rows, total := m.agentCounts(selected)
	showSelect := len(rows) >= 2 || selected != ""
	ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
		parsed := logic.PageScope{Scope: m.scope.scope}
		if m.scope.path != "" {
			parsed.ProjectPath = &m.scope.path
		}
		page.ScopeControl(m.t, m.env.Projects(), parsed, 42, m.selectScope)
		if !showSelect {
			return
		}
		all := fmt.Sprintf("%s (%d)", m.t.T("allAgentsFilter"), total)
		value := all
		for _, r := range rows {
			if r.id == selected {
				value = fmt.Sprintf("%s (%d)", r.name, r.count)
			}
		}
		kit.Select("CpuChip", value, m.t.T("filterByAgent"), 58, func(menu *ui.Menu) {
			menu.Item(all).Checked(selected == "").OnClick(func() { m.agent.Set("") })
			for _, r := range rows {
				menu.Item(fmt.Sprintf("%s (%d)", r.name, r.count)).Checked(selected == r.id).
					OnClick(func() { m.agent.Set(r.id) })
			}
		})
	})
	if cost, ok := m.cost(rows, selected); ok {
		ui.Box().Style(s.PaddingTop(kit.Space1_5)).Children(func() { m.costLine(cost) })
	}
}

func (m *Model) searchHeader() {
	page.SearchHeader(m.query, m.t.T("searchSkills"), func() {
		ui.Dynamic(func() {
			if m.multi.Get() {
				kit.IconButton("CheckCircle", 16, 32, kit.Accent, m.t.T("doneSelecting"), m.toggleMulti).
					Style(s.Background(kit.Accent.Alpha(.1))).Tooltip(m.t.T("doneSelecting"))
				return
			}
			kit.IconButton("RectangleStack", 16, 32, kit.Muted, m.t.T("multiSelect"), m.toggleMulti).Tooltip(m.t.T("multiSelect"))
		})
		kit.Dropdown(kit.IconButton("Plus", 16, 32, kit.DefaultForeground, m.t.T("addSkill"), nil), []kit.MenuItem{
			{Label: m.t.T("createCustomSkill"), OnClick: func() { m.openPanel("create") }},
			{Label: m.t.T("importFromFile"), OnClick: func() { m.openPanel("import") }},
			{Label: m.t.T("importRemoteSource"), OnClick: func() { m.openPanel("import-github") }},
		})
		ui.Dynamic(func() {
			m.version.Get()
			busy := m.loadingSkills || m.checking || m.refreshing
			b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, m.t.T("refreshSkills"), m.refreshSkills)
			kit.TwoLineTip(b, m.t.T("refreshSkills"), m.lastChecked())
			switch {
			case busy:
				// The React icon's animate-spin. The button is round, so
				// turning all of it looks the same.
				kit.Spin(b.Disabled(true), time.Second)
			case !m.scope.ready():
				b.Disabled(true)
			}
		})
	})
}

// statusStrip says what of the list could not be read, and what has updates.
func (m *Model) statusStrip() {
	m.version.Get()
	retry := func() { kit.Button(kit.Ghost, kit.ButtonSm, "", m.t.T("retry"), m.refresh) }
	// The last answer stays on screen when reading it again fails.
	if err := cmp.Or(m.skillsErr, m.lockErr); err != nil {
		strip("ExclamationTriangle", kit.Danger, m.t.T("errorBoundaryTitle"), page.Reason(err), retry)
	}
	if m.updateErr != nil {
		strip("ExclamationTriangle", kit.Danger, m.t.T("skillUpdateCheckError"), page.Reason(m.updateErr), retry)
	}
	if n := len(m.api.Unreached(m.scope.scope, m.scope.path)); n > 0 {
		strip("ExclamationTriangle", kit.Warning, m.t.T("unreachedSources", "count", n), "", func() {
			kit.Button(kit.Ghost, kit.ButtonSm, "", m.t.T("unreachedSourcesShow"), func() { m.unreachedOpen.Set(true) })
		})
	}
	m.statusRows()
}

// strip is one notice above the list, with an optional line of detail.
func strip(icon string, color s.Color, text, detail string, action func()) {
	ui.Row().Role(ui.RoleStatus).Style(
		s.MarginX(kit.Space3), s.MarginBottom(kit.Space2), s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true),
		s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.BorderWidth(1), s.BorderColor(kit.Separator),
	).Children(func() {
		kit.Icon(icon, 16, color)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0))).Children(func() {
			kit.Line(text, kit.TextXS, kit.LineXS, kit.Foreground)
			if detail != "" {
				// Wrapped, not cut: the status is at the end of the reason. A
				// query string is one word too wide for the column, which
				// would push the button out, so it may break after each "&".
				kit.Text(strings.ReplaceAll(detail, "&", "&\u200b"), kit.TextXS, kit.LineXS, kit.Muted)
			}
		})
		action()
	})
}

// skillListView is the list of the page: its data, and what a row does.
func (m *Model) skillListView() *page.TaggedSkillList {
	c := ui.Current()
	list := &page.SkillList{
		T: m.t,
		Data: func() page.SkillListData {
			m.version.Get()
			sources := map[string]string{}
			for _, e := range m.lock {
				if _, ok := sources[e.Name]; !ok {
					sources[e.Name] = e.Source
				}
			}
			var starred []string
			for name, on := range m.starred {
				if on {
					starred = append(starred, name)
				}
			}
			groups := m.groups
			if wanted := m.tagFilter.Get(); len(wanted) > 0 {
				groups = slices.DeleteFunc(slices.Clone(groups), func(g group) bool {
					return !logic.MatchesTagFilter(m.tags[g.Name], wanted)
				})
			}
			return page.SkillListData{
				Groups: groups, Sources: sources, Updates: m.updates, Starred: starred,
				Query: m.query.Get(), Agent: m.agent.Get(), SelectedSource: m.selectedSource(),
			}
		},
		Selected: func(name string) bool {
			m.version.Get()
			if m.multi.Get() {
				return m.sel.Has(name)
			}
			g, ok := m.active()
			return ok && g.Name == name
		},
		Click:          func(name string, ordered []string) { m.clickSkill(name, ordered, c.Modifiers()) },
		Changed:        m.changed,
		OnViewSource:   m.showSource,
		OnManageAgents: m.manageGroup,
		OnResolveAuth:  m.resolveAuth,
	}
	return &page.TaggedSkillList{SkillList: list, Tags: func(name string) []string {
		m.version.Get()
		return m.tags[name]
	}}
}

func (m *Model) skillList() {
	// Until both arrive the list has nothing to say about what is installed.
	kit.DynamicOn(func() bool { m.version.Get(); return m.loadingLock || m.skills == nil }, func(loading bool) {
		if loading {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
			return
		}
		m.list.Virtual(m.t.T("skills")).OnKey(func(e ui.KeyEvent) bool {
			switch e.Key {
			case ui.KeyDown:
				m.step(1)
			case ui.KeyUp:
				m.step(-1)
			default:
				return false
			}
			return true
		})
	})
}

// step moves the selection to the next or previous skill of the list.
func (m *Model) step(by int) {
	names := m.list.Names()
	g, _ := m.active()
	i := slices.Index(names, g.Name) + by
	if i >= 0 && i < len(names) {
		m.selectSkill(names[i])
	}
}
