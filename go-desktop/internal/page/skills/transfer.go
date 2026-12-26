package skills

// The skill half of components/transfer-dialog.tsx.

import (
	"context"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// destination is the global scope or a project, by its path.
const globalDestination = "global"

// Transfer copies the skill of g to another scope. projectPath is the root of
// g's project, "" for a global skill.
func (d *Dialogs) Transfer(g page.SkillGroup, projectPath string) {
	e, t := d.e, d.e.T
	primary := g.Items[0]
	name, agent, from := primary.Name, deref(primary.Agent), sourceOf(primary)
	if agent == "" {
		agent = "claude"
	}
	root := ""
	if from == "project" {
		root = projectPath
	}
	chosen, selected := ui.NewSignal(""), ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	states, applying := newStates(), ui.NewSignal(false)

	d.show(func(open *ui.Signal[bool]) {
		var places []string
		if from == "project" {
			places = append(places, globalDestination)
		}
		projects := e.Projects()
		for _, p := range projects {
			if from == "global" || p.Path != root {
				places = append(places, p.Path)
			}
		}
		lists := map[string]*page.Query[[]api.SkillResponse]{}
		for _, at := range places {
			o := query.SkillList(e.API, "project", at)
			if at == globalDestination {
				o = query.SkillList(e.API, "global", "")
			}
			lists[at] = page.Use(e, o)
		}
		label := func(at string) string {
			if at == globalDestination {
				return t.T("globalScope")
			}
			if i := slices.IndexFunc(projects, func(p logic.Project) bool { return p.Path == at }); i >= 0 {
				return projects[i].Name
			}
			return at
		}
		loading := func() bool {
			// Every one is read, so that every one is followed.
			busy := false
			for _, q := range lists {
				busy = q.State().Fetching || busy
			}
			return busy
		}
		// unread is why what the chosen destination holds is unknown.
		unread := func() error {
			if q := lists[chosen.Get()]; q != nil {
				if st := q.State(); !st.HasData {
					return st.Err
				}
			}
			return nil
		}
		// there are the agents of the destination that have the skill already.
		there := func() []string {
			var ids []string
			if q := lists[chosen.Get()]; q != nil {
				for _, sk := range q.State().Data {
					if sk.Name == name && deref(sk.Agent) != "" {
						ids = append(ids, *sk.Agent)
					}
				}
			}
			return ids
		}
		ready := func() bool {
			busy, err, has, picked := loading(), unread(), there(), selected.Get()
			return chosen.Get() != "" && !applying.Get() && !busy && err == nil &&
				slices.ContainsFunc(picked, func(id string) bool { return !slices.Contains(has, id) })
		}
		transfer := func() {
			if !ready() {
				return
			}
			at, agents := chosen.Peek(), slices.Clone(selected.Peek())
			req := api.TransferRequest{Source: api.ResourceLocatorDto{
				Agent: agent, Scope: api.InstallScopeDto(from), ProjectRoot: ptr(root), Name: name,
			}}
			for _, id := range agents {
				to := api.TargetDto{Agent: id, Scope: api.InstallScopeDtoGlobal}
				if at != globalDestination {
					to.Scope, to.ProjectRoot = api.InstallScopeDtoProject, &at
				}
				req.Destinations = append(req.Destinations, to)
			}
			applying.Set(true)
			states.Set(each(agents, agentState{pending: true}))
			go func() {
				res, err := e.API.TransferSkill(context.Background(), req)
				e.Queries.SkillsWritten()
				e.Queries.McpsWritten()
				e.Queries.SubAgentsWritten()
				e.Post(func() {
					applying.Set(false)
					if err != nil {
						d.toast(kit.StatusDanger, err.Error())
						// React leaves the rows turning here.
						states.Set(each(agents, agentState{failed: true, why: err.Error()}))
						return
					}
					states.Set(results(res.Results))
					d.batch(res, "transferApplied", open)
				})
			}()
		}

		kit.Modal(open, kit.ModalOptions{Title: t.T("transfer"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			ui.Column().Style(
				bodyInset, s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true), s.When(applying.Get, s.PaddingBottom(0)),
			).Children(func() {
				kit.Text(t.T("transferDescription", "name", name), kit.TextSm, kit.LineSm, kit.Muted)
				if len(places) == 0 {
					kit.Text(t.T("noTransferDestinations"), kit.TextSm, kit.LineSm, kit.Muted)
					return
				}
				ui.Column().Style(s.Align(s.Stretch)).Children(func() {
					title := kit.Label(t.T("selectDestinationScope"))
					kit.SelectBox(chosen, places, kit.SelectOptions{
						Secondary: true, NoMark: true, Name: label, Placeholder: t.T("selectScopePlaceholder"),
					}).LabelledBy(title).AutoFocus()
				})
				// Another destination starts over.
				ui.Watch(chosen.Get, func(string, string) {
					selected.Set(nil)
					states.Set(nil)
				})
				kit.DynamicOn(chosen.Get, func(at string) {
					if at == "" {
						return
					}
					d.copyTo(t.T("selectAgentsForCopy", "destination", label(at)), at, lists[at], loading, unread, agentList{
						selected: selected.Get, change: selected.Set, states: states, disabled: applying.Get,
						locked: func(id string) bool { return slices.Contains(there(), id) },
						name:   t.T("selectAgentsForCopy", "destination", label(at)), empty: t.T("noTargetAgents"),
						diff: func(id string) string {
							switch {
							case slices.Contains(there(), id):
								return "installed"
							case slices.Contains(selected.Get(), id):
								return "adding"
							}
							return "unconfigured"
						},
					}, applying.Get)
				})
				ui.Show(applying.Get, func() {
					kit.Text(t.T("copyingToTargets", "count", len(selected.Peek())), kit.TextSm, kit.LineSm, kit.Muted)
				})
			})
		}, func() {
			underLine := s.When(applying.Get, s.MarginTop(-12))
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Style(underLine)
			copyButton(t.T("transfer"), applying.Get, transfer).Disabled(func() bool { return !ready() }).Style(underLine)
		})
	})
}

func (d *Dialogs) copyTo(heading, at string, list *page.Query[[]api.SkillResponse], loading func() bool, unread func() error, l agentList, busy func() bool) {
	t, scope := d.e.T, "project"
	if at == globalDestination {
		scope = "global"
	}
	ui.Column().Style(s.Align(s.Stretch)).Children(func() {
		kit.Label(heading)
		ui.Column().Style(s.Align(s.Stretch), s.When(busy, s.Opacity(.5))).Children(func() {
			type shown struct {
				loading bool
				why     string
			}
			kit.DynamicOn(func() shown {
				v := shown{loading: loading()}
				if err := unread(); err != nil {
					v.why = err.Error()
				}
				return v
			}, func(v shown) {
				switch {
				case v.loading:
					ui.Row().Style(s.Padding(kit.Space6+kit.Space2, 0), s.Justify(s.Center)).Label(t.T("loadingDestinations")).Children(func() {
						kit.Spin(kit.Icon("ArrowPath", 20, kit.Muted), time.Second)
					})
				case v.why != "":
					// What is installed there is unknown, which is not nothing.
					d.loadFailed(unread(), func() { list.Refetch() })
				default:
					ui.Dynamic(func() {
						rows := l
						for _, a := range d.e.Agents().UsableInfo() {
							if logic.SupportsSkillMutation(a, scope) {
								rows.agents = append(rows.agents, a)
							}
						}
						d.agentList(rows)
					})
				}
			})
		})
	})
}

// copyButton is a primary button with a turning arrow while busy.
func copyButton(label string, busy func() bool, click func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(kit.ButtonMd), s.PaddingX(kit.Space4), s.Gap(kit.Space2), s.Radius(kit.RadiusCard), s.NoShrink(true),
		s.Background(kit.Accent), s.Hover(s.Background(kit.AccentHover)), s.Pressed(s.Scale(.97)),
		s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(.5)),
	).Label(label).OnClick(click)
	b.Children(func() {
		ui.Show(busy, func() { kit.Spin(kit.Icon("ArrowPath", 16, kit.AccentForeground), time.Second) })
		kit.Line(label, kit.TextSm, kit.LineSm, kit.AccentForeground).Style(s.FontWeight(s.Medium))
	})
	return b
}
