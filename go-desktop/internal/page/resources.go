package page

// components/unified-resource-list.tsx: everything a project has, in one list.

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// ResourceData is what a Resources list shows.
type ResourceData struct {
	Mcps      []api.McpResponse
	Skills    []api.SkillResponse
	SubAgents []api.SubAgentResponse
	// Sources is the source the lock records for each skill name.
	Sources                    map[string]string
	Updates                    []api.SkillUpdateResponse
	StarredSkills, StarredMcps []string
	Loading, Refreshing        bool
}

// Resources is the list column of a project: MCP servers, skills and
// sub-agents.
type Resources struct {
	Env   *Env
	Query *ui.Signal[string]
	// Data is read, and followed, as the list is made.
	Data func() ResourceData
	// Mcps and Skills are what is chosen. MultiSelect, when not nil, adds the
	// toggle to check several; SelectionChanged, which may be nil, is told
	// which of "mcp" or "skill" was clicked.
	Mcps, Skills     *Selection
	MultiSelect      *ui.Signal[bool]
	SelectionChanged func(kind string)
	// SubAgent is the merge key of the chosen sub-agent, followed.
	SubAgent         func() string
	OnSelectSubAgent func(key string)
	// OnCreateMcp gets "manual" or "import", OnCreateSkill "local", "import" or
	// "github". A nil OnCreateSubAgent leaves its section out of the menu.
	OnCreateMcp, OnCreateSkill func(kind string)
	OnCreateSubAgent           func()
	OnRefresh                  func()
	// OnDelete, when not nil, offers deleting what is checked.
	OnDelete     func()
	OnViewSource func(source string)

	skills *SkillList
}

type subAgentGroup struct {
	key   string
	items []api.SubAgentResponse
}

// visibleSubAgents merges those that say the same, and keeps the groups a
// usable agent has.
func visibleSubAgents(all []api.SubAgentResponse, usable func(string) bool) []subAgentGroup {
	var out []subAgentGroup
	at := map[string]int{}
	for _, a := range all {
		key := logic.SubAgentMergeKey(a)
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, subAgentGroup{key: key})
		}
		out[i].items = append(out[i].items, a)
	}
	return slices.DeleteFunc(out, func(g subAgentGroup) bool {
		return !slices.ContainsFunc(g.items, func(a api.SubAgentResponse) bool {
			agent := text(a.Agent)
			return agent == "" || usable(agent)
		})
	})
}

func (r *Resources) changed(kind string) {
	if r.SelectionChanged != nil {
		r.SelectionChanged(kind)
	}
}

func (r *Resources) parts() (ResourceData, Agents, []McpGroup, []SkillGroup, []subAgentGroup) {
	d, a := r.Data(), r.Env.Agents()
	return d, a, GroupMcps(d.Mcps, a.Usable), GroupSkills(d.Skills, a.Usable), visibleSubAgents(d.SubAgents, a.Usable)
}

// Show makes the column. Its parent is a row that stretches what it holds.
func (r *Resources) Show() {
	t := r.Env.T
	toggling := func() bool { return r.MultiSelect != nil && r.MultiSelect.Peek() }
	c := ui.Current()
	r.skills = &SkillList{
		T: t,
		Data: func() SkillListData {
			d, a := r.Data(), r.Env.Agents()
			return SkillListData{
				Groups: GroupSkills(d.Skills, a.Usable), Sources: d.Sources, Updates: d.Updates,
				Starred: d.StarredSkills, Query: r.Query.Get(),
			}
		},
		Selected: func(name string) bool { return r.Skills.Has(name) },
		Click: func(name string, ordered []string) {
			r.Skills.Click(name, ordered, c.Modifiers(), toggling(), true)
			r.changed("skill")
		},
		Changed:      r.Env.Changed,
		OnViewSource: r.OnViewSource,
	}
	TourAnchor(r.Env, "project-resources", ui.Column()).Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		TourAnchor(r.Env, "project-search", ui.Column()).Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			SearchHeader(r.Query, t.T("searchResources"), r.actions)
		})
		// Outside the scroll view, which is as high as what it holds.
		kit.DynamicOn(func() bool { return r.Data().Loading }, func(loading bool) {
			if loading {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() { ui.Dynamic(r.body) })
		})
		count := func() int {
			if r.MultiSelect == nil || !r.MultiSelect.Get() {
				return 0
			}
			return len(r.Mcps.Keys()) + len(r.Skills.Keys())
		}
		total := func() int {
			_, _, mcps, skills, _ := r.parts()
			return len(mcps) + len(skills)
		}
		if r.OnDelete != nil {
			FloatingBar(t, count, total, nil, nil, r.OnDelete)
		}
	})
}

func (r *Resources) actions() {
	t := r.Env.T
	if r.MultiSelect != nil {
		kit.DynamicOn(r.MultiSelect.Get, func(on bool) {
			icon, label, color := "RectangleStack", t.T("multiSelect"), kit.Muted
			if on {
				icon, label, color = "CheckCircle", t.T("doneSelecting"), kit.Accent
			}
			b := TourAnchor(r.Env, "project-multi-select", kit.IconButton(icon, 16, 32, color, label, func() {
				r.MultiSelect.Set(!on)
				if on {
					r.Mcps.Set()
					r.Skills.Set()
				}
			}))
			if on {
				b.Style(s.Background(kit.AccentSoft))
			}
		})
	}
	items := []kit.MenuItem{
		{Header: t.T("mcpServers"), Icon: "Server"},
		{Label: t.T("manualCreation"), Icon: "Plus", Indent: true, OnClick: func() { r.OnCreateMcp("manual") }},
		{Label: t.T("importFromJson"), Icon: "ArrowDownTray", Indent: true, OnClick: func() { r.OnCreateMcp("import") }},
		{Separator: true},
		{Header: t.T("skills"), Icon: "BookOpen"},
		{Label: t.T("createCustomSkill"), Icon: "CommandLine", Indent: true, OnClick: func() { r.OnCreateSkill("local") }},
		{Label: t.T("importFromFile"), Icon: "ArrowDownTray", Indent: true, OnClick: func() { r.OnCreateSkill("import") }},
		{Label: t.T("importRemoteSource"), Icon: "GitHub", Indent: true, OnClick: func() { r.OnCreateSkill("github") }},
	}
	if r.OnCreateSubAgent != nil {
		items = append(items,
			kit.MenuItem{Separator: true},
			kit.MenuItem{Header: t.T("subAgents"), Icon: "CpuChip"},
			kit.MenuItem{Label: t.T("createSubAgent"), Icon: "Plus", Indent: true, OnClick: r.OnCreateSubAgent},
		)
	}
	kit.Dropdown(TourAnchor(r.Env, "project-add-resource", kit.IconButton("Plus", 16, 32, kit.DefaultForeground, t.T("add"), nil)), items)
	kit.DynamicOn(func() bool { return r.Data().Refreshing }, func(busy bool) {
		b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, t.T("refreshResources"), r.OnRefresh)
		if busy {
			kit.Spin(b, time.Second)
		}
	})
}

func (r *Resources) body() {
	t := r.Env.T
	d, a, mcps, skills, subAgents := r.parts()
	query := r.Query.Get()
	if len(mcps) > 0 {
		SectionHeader("Server", t.T("mcpServers"), len(mcps))
		c := ui.Current()
		McpList(t, a, ShownMcps(mcps, query, d.StarredMcps), d.StarredMcps, r.Mcps.Has, func(key string, ordered []string) {
			r.Mcps.Click(key, ordered, c.Modifiers(), r.MultiSelect != nil && r.MultiSelect.Peek(), false)
			r.changed("mcp")
		})
	}
	if len(skills) > 0 {
		SectionHeader("BookOpen", t.T("skills"), len(skills))
		r.skills.Inline()
	}
	if len(subAgents) > 0 {
		SectionHeader("CpuChip", t.T("subAgents"), len(subAgents))
		ui.Column().Style(s.Padding(kit.Space2), s.Gap(kit.Space1), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			for _, g := range subAgents {
				name := g.items[0].Name
				if !strings.Contains(strings.ToLower(name), strings.ToLower(query)) {
					continue
				}
				ListItem(name, func() bool { return r.SubAgent != nil && r.SubAgent() == g.key }, func() {
					if r.OnSelectSubAgent != nil {
						r.OnSelectSubAgent(g.key)
					}
				}, func() {
					kit.Icon("CpuChip", 16, kit.Muted)
					kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
				}).Key(g.key)
			}
		})
	}
	if len(mcps)+len(skills)+len(subAgents) == 0 {
		ui.Column().Style(s.Padding(kit.Space6, kit.Space3), s.Gap(kit.Space1), s.Align(s.Center)).Children(func() {
			if query == "" {
				kit.Text(t.T("noProjectResources"), kit.TextSm, kit.LineSm, kit.Muted)
				return
			}
			kit.Text(t.T("noResourcesMatch"), kit.TextSm, kit.LineSm, kit.Muted)
			kit.Text("“"+query+"”", kit.TextXS, kit.LineXS, kit.Muted)
		})
	}
}
