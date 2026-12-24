// Package inference is the inference providers page
// (pages/inference-providers.tsx and pages/inference-providers/).
package inference

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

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
	detailPanel panelKind = iota
	createPanel
	editPanel
	agentsPanel
)

// panel is what the right side shows: name is the latin name of the provider of
// a detail or an edit panel, agent the coding agent of an agents panel.
type panel struct {
	kind        panelKind
	agent, name string
}

type view struct {
	e         *page.Env
	providers *page.Query[[]api.InferenceProviderResponse]
	presets   *page.Query[[]api.InferenceProviderPresetResponse]
	search    *ui.Signal[string]
	panel     *ui.Signal[panel]
	// selected is the latin name last chosen, "" for the first provider.
	selected *ui.Signal[string]
}

// View makes the page.
func View(e *page.Env, _ *ui.Route) {
	v := &view{
		e: e, providers: page.Use(e, query.Providers(e.API)), presets: page.Use(e, query.ProviderPresets(e.API)),
		search: ui.NewSignal(""), panel: ui.NewSignal(panel{}), selected: ui.NewSignal(""),
	}
	// Once something has answered the page stays, so that a retry does not
	// make anew what is being typed into.
	answered := false
	ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(func() bool {
			st := v.providers.State()
			answered = answered || st.HasData || st.Err != nil
			return answered
		}, func(ready bool) {
			if !ready {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
				return
			}
			v.listColumn()
			v.panelColumn()
		})
	})
}

func (v *view) list() []api.InferenceProviderResponse { return v.providers.State().Data }

func (v *view) find(latinName string) (api.InferenceProviderResponse, bool) {
	list := v.list()
	i := slices.IndexFunc(list, func(p api.InferenceProviderResponse) bool { return p.LatinName == latinName })
	if i < 0 {
		return api.InferenceProviderResponse{}, false
	}
	return list[i], true
}

// active is the latin name of the chosen provider, the first one's when the
// chosen one is not there, "" when there is none.
func (v *view) active() string {
	chosen := v.selected.Get()
	if _, ok := v.find(chosen); ok {
		return chosen
	}
	if list := v.list(); len(list) > 0 {
		return list[0].LatinName
	}
	return ""
}

type codingAgent struct{ id, name string }

func (v *view) codingAgents() []codingAgent {
	var out []codingAgent
	for _, a := range v.e.Agents().List {
		if a.IsUsable && (a.ID == "opencode" || a.ID == "codex" || a.ID == "claude") {
			out = append(out, codingAgent{a.ID, a.DisplayName})
		}
	}
	return out
}

// resolved is the panel to show: the chosen one, or the detail when its agent
// is not there.
func (v *view) resolved() panel {
	p := v.panel.Get()
	if p.kind == agentsPanel && !slices.ContainsFunc(v.codingAgents(), func(a codingAgent) bool { return a.id == p.agent }) {
		p = panel{}
	}
	if p.kind == detailPanel {
		p.name = v.active()
	}
	return p
}

func (v *view) create() {
	v.selected.Set("")
	v.panel.Set(panel{kind: createPanel})
}

func (v *view) show(latinName string) {
	v.selected.Set(latinName)
	v.panel.Set(panel{kind: detailPanel})
}

func (v *view) edit(latinName string) {
	v.selected.Set(latinName)
	if _, ok := v.find(latinName); !ok {
		v.panel.Set(panel{kind: detailPanel})
		return
	}
	v.panel.Set(panel{kind: editPanel, name: latinName})
}

// matches is Fuse's test with ignoreLocation, as far as the port of it goes: a
// text holding the query matches wherever it holds it.
//
// shortcut: what matches is not ranked by score, and presets take the looser
// threshold of logic.Matches (0.4, not 0.3); port Fuse's ranking if the order
// of a search matters.
func matches(q string, texts ...string) bool {
	q = strings.TrimSpace(q)
	lower := strings.ToLower(q)
	return q == "" || slices.ContainsFunc(texts, func(text string) bool {
		return strings.Contains(strings.ToLower(text), lower) || logic.Matches(q, text)
	})
}

func (v *view) listColumn() {
	t := v.e.T
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		page.SearchHeader(v.search, t.T("searchInferenceProviderResources"), func() {
			iconButton(button{icon: "Plus", label: t.T("createInferenceProvider"), tip: t.T("add"), click: v.create})
			iconButton(button{
				icon: "ArrowPath", label: t.T("refreshInferenceProviders"), tip: t.T("refresh"),
				turn: func() bool { return v.providers.State().Fetching }, click: v.providers.Refetch,
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			v.agentRows()
			v.providerRows()
		})
	})
}

func listNote(text string) {
	ui.Box().Style(s.Padding(kit.Space4), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
		kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
	})
}

// failure says why something could not be read, and offers to read it again.
func (v *view) failure(err error, retry func()) ui.Element {
	t := v.e.T
	return kit.Notice(kit.NoticeOptions{
		Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: err.Error(),
		Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), retry) },
	})
}

// errorKey is what a DynamicOn follows of an error.
func errorKey(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// failed shows why something could not be read while why returns an error.
func (v *view) failed(why func() error, retry func()) {
	ui.DynamicOn(func() string { return errorKey(why()) }, func(message string) {
		if message == "" {
			return
		}
		ui.Box().Style(s.Padding(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			v.failure(why(), retry)
		})
	})
}

// follow is a list box whose choice is chosen, telling pick of another one.
func follow(label string, options []kit.Option, chosen func() string, pick func(string)) {
	selected := ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	ui.Watch(chosen, func(id, _ string) {
		if id == "" {
			selected.Set(nil)
			return
		}
		selected.Set([]string{id})
	})
	ui.Watch(func() string {
		if ids := selected.Get(); len(ids) > 0 {
			return ids[0]
		}
		return ""
	}, func(id, _ string) {
		if id != "" && id != chosen() {
			pick(id)
		}
	})
	kit.FollowListBox(label, options, selected).Style(s.Padding(kit.Space2), s.NoShrink(true))
}

func rowOption(id, name string, mark func()) kit.Option {
	return kit.Option{ID: id, Label: name, Content: func() {
		ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			mark()
			kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
		})
	}}
}

func (v *view) agentRows() {
	t := v.e.T
	shown := func() (out []codingAgent) {
		for _, a := range v.codingAgents() {
			if matches(v.search.Get(), a.name, a.id) {
				out = append(out, a)
			}
		}
		return out
	}
	ui.DynamicOn(func() int { return len(shown()) }, func(n int) {
		page.SectionHeader("CpuChip", t.T("codingAgents"), n)
	})
	type state struct {
		loading, searching bool
		agents, why        string
	}
	ui.DynamicOn(func() state {
		a := v.e.Agents()
		return state{
			loading: !a.Loaded && a.Err == nil, searching: strings.TrimSpace(v.search.Get()) != "",
			agents: fmt.Sprint(v.codingAgents(), shown()), why: errorKey(a.Err),
		}
	}, func(st state) {
		switch {
		case st.why != "":
			// Not "no agents": what there is could not be asked.
			ui.Box().Style(s.Padding(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				v.failure(v.e.Agents().Err, v.e.RetryAgents)
			})
		case st.loading:
			ui.Row().Style(s.Padding(kit.Space4), s.Justify(s.Center), s.NoShrink(true)).Children(func() { kit.Spinner(24) })
		default:
			var options []kit.Option
			for _, a := range v.codingAgents() {
				if matches(v.search.Peek(), a.name, a.id) {
					options = append(options, rowOption(a.id, a.name, func() { page.AgentIcon(a.id, a.name, page.IconXS, false) }))
				}
			}
			if len(options) == 0 {
				if st.searching {
					listNote(t.T("noCodingAgentsMatch"))
				} else {
					listNote(t.T("noAgentsAvailable"))
				}
				return
			}
			follow(t.T("codingAgents"), options, func() string {
				if p := v.resolved(); p.kind == agentsPanel {
					return p.agent
				}
				return ""
			}, func(id string) {
				v.selected.Set("")
				v.panel.Set(panel{kind: agentsPanel, agent: id})
			})
		}
	})
}

func (v *view) filtered() (out []api.InferenceProviderResponse) {
	q := v.search.Get()
	for _, p := range v.list() {
		texts := append([]string{p.DisplayName, p.LatinName, p.APIBaseURL, string(p.Format)}, p.Models...)
		if matches(q, texts...) {
			out = append(out, p)
		}
	}
	return out
}

func (v *view) providerRows() {
	t := v.e.T
	ui.DynamicOn(func() int { return len(v.filtered()) }, func(n int) {
		page.SectionHeader("Server", t.T("inferenceProviders"), n)
	})
	// The last answer stays on screen when reading it again fails, and no
	// answer is not the same as no providers.
	v.failed(func() error { return v.providers.State().Err }, v.providers.Refetch)
	type state struct {
		unread, none bool
		rows         string
	}
	ui.DynamicOn(func() state {
		st := v.providers.State()
		var rows []any
		for _, p := range v.filtered() {
			rows = append(rows, []any{p.LatinName, p.DisplayName, p.Format, p.Preset})
		}
		b, _ := json.Marshal(rows)
		return state{unread: !st.HasData, none: len(st.Data) == 0, rows: string(b)}
	}, func(st state) {
		if st.unread {
			if v.providers.State().Fetching {
				ui.Row().Style(s.Padding(kit.Space4), s.Justify(s.Center), s.NoShrink(true)).Children(func() { kit.Spinner(24) })
			}
			return
		}
		var options []kit.Option
		for _, p := range v.filtered() {
			options = append(options, rowOption(p.LatinName, p.DisplayName, func() { v.providerIcon(p.Format, p.Preset) }))
		}
		if len(options) == 0 {
			if st.none {
				listNote(t.T("noInferenceProviders"))
			} else {
				listNote(t.T("noInferenceProvidersMatch"))
			}
			return
		}
		follow(t.T("inferenceProviders"), options, func() string {
			if p := v.resolved(); p.kind == detailPanel || p.kind == editPanel {
				return p.name
			}
			return ""
		}, v.show)
	})
}

func (v *view) panelColumn() {
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
		ui.DynamicOn(v.resolved, func(p panel) {
			switch p.kind {
			case agentsPanel:
				v.agentPanel(p.agent)
			case createPanel:
				v.form(nil)
			case editPanel:
				if provider, ok := v.find(p.name); ok {
					v.form(&provider)
					return
				}
				v.detail(p.name)
			default:
				v.detail(p.name)
			}
		})
	})
}

// scroller is the scrolling right side with its padded column.
func scroller(body func()) {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(body)
	})
}

// reread marks what is stale and waits for the list, so that what follows finds
// what was written. It is called off the UI thread.
func (v *view) reread() {
	v.e.Queries.ProvidersChanged()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A failure shows above the list, by the query itself.
	_, _ = query.FetchFresh(ctx, v.e.Queries, query.Providers(v.e.API))
}

func (v *view) success(title string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: title})
}

func (v *view) danger(title string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title})
}

// gone reports, once the component being made has gone, that it has.
func gone() *bool {
	left := false
	ui.OnCleanup(func() { left = true })
	return &left
}
