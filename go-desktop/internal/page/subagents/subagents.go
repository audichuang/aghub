// Package subagents is the sub-agents page (pages/settings/sub-agents.tsx).
package subagents

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"encoding/json/v2"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

type panelKind int

const (
	emptyPanel panelKind = iota
	createPanel
	detailPanel
	editPanel
)

// panel is what the right side shows; key is the merge key of its sub-agent.
type panel struct {
	kind panelKind
	key  string
}

// group is the sub-agents that say the same, one per agent that has it.
type group struct {
	key   string
	items []api.SubAgentResponse
}

func (g group) primary() api.SubAgentResponse { return g.items[0] }

func (g group) agentIDs() []string {
	var ids []string
	for _, item := range g.items {
		if item.Agent != nil {
			ids = append(ids, *item.Agent)
		}
	}
	return ids
}

// visible reports that an agent in use has one of them.
func (g group) visible(a page.Agents) bool {
	return slices.ContainsFunc(g.items, func(item api.SubAgentResponse) bool {
		return item.Agent == nil || a.Usable(*item.Agent)
	})
}

type stage int

const (
	loading stage = iota
	failed
	ready
)

// snapshot is everything the page draws from its queries. It is replaced only
// when one of them says something else, so that nothing is made anew, and no
// input or focus lost, by a fetch that changed nothing.
type snapshot struct {
	stage    stage
	err      error // why there is nothing, or why what shows is old
	groups   []group
	agents   page.Agents
	projects []logic.Project
}

func (d snapshot) group(key string) (group, bool) {
	i := slices.IndexFunc(d.groups, func(g group) bool { return g.key == key })
	if i < 0 {
		return group{}, false
	}
	return d.groups[i], true
}

// capable are the agents in use that keep sub-agents in scope.
func (d snapshot) capable(scope string) []api.AgentInfo {
	return slices.DeleteFunc(d.agents.UsableInfo(), func(a api.AgentInfo) bool {
		return !logic.SupportsSubAgentScope(a, scope)
	})
}

type view struct {
	e      *page.Env
	list   *page.Query[[]api.SubAgentResponse]
	data   *ui.Signal[snapshot]
	search *ui.Signal[string]
	panel  *ui.Signal[panel]
	// As the React page's mutations, one flag for whichever group they are of.
	updating, deleting *ui.Signal[bool]
	// instruction keeps the accordion open while another sub-agent is chosen,
	// as React keeps the state of the detail it does not remake.
	instruction *ui.Signal[bool]
	// "global" and "", or "project" and its root.
	scope, root string
	// empty, when set, is shown where this page offers to create a sub-agent.
	empty func()
}

func newView(e *page.Env, scope, root string) *view {
	v := &view{
		e: e, data: ui.NewSignalFunc[snapshot](snapshot{}, nil), search: ui.NewSignal(""), panel: ui.NewSignal(panel{}),
		updating: ui.NewSignal(false), deleting: ui.NewSignal(false), instruction: ui.NewSignal(false),
		scope: scope, root: root,
	}
	v.list = page.Use(e, v.listQuery())
	ui.Watch(v.signature, func(string, string) { v.data.Set(v.read()) })
	// Anything but the detail takes the accordion away.
	ui.Watch(func() bool { return v.panel.Get().kind == detailPanel }, func(on, _ bool) {
		if !on {
			v.instruction.Set(false)
		}
	})
	return v
}

// A project's page reads every scope and keeps its own, as React does.
func (v *view) listQuery() query.Options[[]api.SubAgentResponse] {
	if v.root == "" {
		return query.SubAgentList(v.e.API, "global", "")
	}
	return query.SubAgentList(v.e.API, "all", v.root)
}

// View makes the page.
func View(e *page.Env, _ *ui.Route) {
	v := newView(e, "global", "")
	ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(func() stage { return v.data.Get().stage }, func(st stage) {
			switch st {
			case loading:
				skeleton()
			case failed:
				v.failure()
			default:
				v.listColumn()
				v.panelColumn()
			}
		})
	})
}

// read gathers the snapshot from the queries.
func (v *view) read() snapshot {
	st := v.list.State()
	d := snapshot{stage: ready, err: st.Err, agents: v.e.Agents(), projects: v.e.Projects()}
	switch {
	case d.agents.Err != nil:
		d.stage, d.err = failed, d.agents.Err
	case st.Err != nil && !st.HasData:
		d.stage = failed
	case !st.HasData || !d.agents.Loaded:
		d.stage = loading
	}
	at := map[string]int{}
	for _, item := range st.Data {
		if v.root != "" && (item.Source == nil || *item.Source != api.ConfigSourceProject) {
			continue
		}
		key := logic.SubAgentMergeKey(item)
		i, ok := at[key]
		if !ok {
			i = len(d.groups)
			at[key] = i
			d.groups = append(d.groups, group{key: key})
		}
		d.groups[i].items = append(d.groups[i].items, item)
	}
	return d
}

// signature changes when what read returns does.
func (v *view) signature() string {
	d := v.read()
	why := ""
	if d.err != nil {
		why = d.err.Error()
	}
	var items []api.SubAgentResponse
	for _, g := range d.groups {
		items = append(items, g.items...)
	}
	b, err := json.Marshal([]any{d.stage, why, items, d.agents.Info, d.agents.UsableInfo(), d.projects})
	if err != nil {
		return fmt.Sprint(err)
	}
	return string(b)
}

// skeleton is SkillsPageSkeleton of App.tsx.
func skeleton() {
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() { kit.Spinner(24) })
}

// failure is the app's error boundary, with a retry that asks again.
func (v *view) failure() {
	t := v.e.T
	ui.Column().Style(s.Grow(1), s.Align(s.Stretch), s.Justify(s.Center)).Children(func() {
		errorState(kit.ErrorLabels{
			Title: t.T("errorBoundaryTitle"), Description: t.T("errorBoundaryDescription"),
			Retry: t.T("retry"), Details: t.T("errorBoundaryDetailsToggle"),
		}, v.data.Peek().err.Error(), v.retry)
	})
}

func (v *view) retry() {
	v.list.Refetch()
	v.e.RetryAgents()
}

func (v *view) create() { v.panel.Set(panel{kind: createPanel}) }

// chosen is the merge key the list shows as selected.
func (v *view) chosen() string {
	if p := v.panel.Get(); p.kind == detailPanel || p.kind == editPanel {
		return p.key
	}
	return ""
}

// filtered are the groups the list shows and how many there are unfiltered.
func (v *view) filtered() (shown []group, all int) {
	d, q := v.data.Get(), strings.ToLower(v.search.Get())
	for _, g := range d.groups {
		if !g.visible(d.agents) {
			continue
		}
		all++
		if strings.Contains(strings.ToLower(g.primary().Name), q) {
			shown = append(shown, g)
		}
	}
	return shown, all
}

func (v *view) listColumn() {
	t := v.e.T
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		page.SearchHeader(v.search, t.T("searchSubAgents"), func() {
			kit.IconOnly(kit.Ghost, kit.ButtonSm, "Plus", t.T("createSubAgent"), v.create)
		})
		// The last answer stays on screen when reading it again fails.
		kit.DynamicOn(func() string {
			if err := v.data.Get().err; err != nil {
				return err.Error()
			}
			return ""
		}, func(why string) {
			if why == "" {
				return
			}
			ui.Box().Style(s.Padding(0, kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Notice(kit.NoticeOptions{
					Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: why,
					Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), v.retry) },
				})
			})
		})
		kit.DynamicOn(func() string {
			shown, all := v.filtered()
			var b strings.Builder
			fmt.Fprintf(&b, "%d %d", all, len(shown))
			d := v.data.Get()
			for _, g := range shown {
				fmt.Fprintf(&b, "\x00%s\x00%v\x00%v", g.key, g.agentIDs(), len(d.agents.UsableInfo()))
			}
			return b.String()
		}, func(string) { v.rows() })
	})
}

func (v *view) rows() {
	t := v.e.T
	// DynamicOn's body follows nothing: the signature above decides.
	d := v.data.Peek()
	var shown []group
	all, q := 0, strings.ToLower(v.search.Peek())
	for _, g := range d.groups {
		if !g.visible(d.agents) {
			continue
		}
		all++
		if strings.Contains(strings.ToLower(g.primary().Name), q) {
			shown = append(shown, g)
		}
	}
	if len(shown) == 0 {
		text := t.T("noSubAgents")
		if all > 0 {
			text = t.T("noResourcesMatch")
		}
		ui.Column().Style(
			s.Grow(1), s.Padding(kit.Space6), s.Gap(kit.Space3), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			kit.Icon("CpuChip", 32, kit.Muted)
			kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
		})
		return
	}
	var initial []string
	if p := v.panel.Peek(); p.kind == detailPanel || p.kind == editPanel {
		initial = []string{p.key}
	}
	selected := ui.NewSignalFunc(initial, slices.Equal[[]string])
	ui.Watch(v.chosen, func(key, _ string) {
		if key == "" {
			selected.Set(nil)
			return
		}
		selected.Set([]string{key})
	})
	ui.Watch(func() string {
		if keys := selected.Get(); len(keys) > 0 {
			return keys[0]
		}
		return ""
	}, func(key, _ string) {
		p := v.panel.Peek()
		if key != "" && (key != p.key || p.kind != editPanel && p.kind != detailPanel) {
			v.panel.Set(panel{detailPanel, key})
		}
	})
	options := make([]kit.Option, len(shown))
	for i, g := range shown {
		name := g.primary().Name
		options[i] = kit.Option{ID: g.key, Label: name, Content: func() {
			ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Icon("CpuChip", 16, kit.Muted)
				kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
				page.AgentIcons(d.agents, g.agentIDs())
			})
		}}
	}
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		kit.FollowListBox(t.T("subAgents"), options, selected).Style(s.Padding(kit.Space2))
	})
}

func (v *view) panelColumn() {
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
		kit.DynamicOn(v.panel.Get, func(p panel) {
			switch p.kind {
			case createPanel:
				v.createForm()
			case detailPanel:
				v.detail(p.key)
			case editPanel:
				v.editForm(p.key)
			default:
				v.nothingChosen()
			}
		})
	})
}

func (v *view) nothingChosen() {
	if v.empty != nil {
		v.empty()
		return
	}
	t := v.e.T
	ui.Column().Style(s.Grow(1), s.Gap(kit.Space4), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		kit.Text(t.T("noSubAgentsDescription"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space2))
		kit.SpacedButton(kit.Primary, kit.ButtonMd, kit.Space2, "Plus", t.T("createSubAgent"), v.create)
	})
}

// scopeOf is where an item is written back to.
func scopeOf(item api.SubAgentResponse) string {
	if item.Source != nil && *item.Source == api.ConfigSourceProject {
		return "project"
	}
	return "global"
}

// each runs do over items at once and waits for all of them, as a
// Promise.allSettled.
func each[T, R any](items []T, do func(T) (R, error)) ([]R, []error) {
	results, errs := make([]R, len(items)), make([]error, len(items))
	var wait sync.WaitGroup
	for i, item := range items {
		wait.Go(func() { results[i], errs[i] = do(item) })
	}
	wait.Wait()
	return results, errs
}

// reread marks every sub-agent list stale after a write and waits for this
// page's, so that what follows finds what was written. It is called off the UI
// thread.
func (v *view) reread() {
	v.e.Queries.Invalidate(query.Key{"sub-agents"}, false)
	// A failure shows above the list, by the query itself.
	_, _ = query.FetchFresh(context.Background(), v.e.Queries, v.listQuery())
}

func (v *view) success(title string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: title})
}

func (v *view) danger(title, description string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title, Description: description})
}
