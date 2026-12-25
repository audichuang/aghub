package subagents

// components/manage-sub-agent-agents-dialog.tsx and the sub-agent half of
// components/transfer-dialog.tsx.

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

const dialogWidth = 512 // sm:max-w-lg

// bodyInset is the p-4 of these dialogs' bodies, less the 3 HeroUI's -m-[3px]
// takes back at the sides.
var bodyInset = s.Padding(kit.Space4, 13)

type dialog struct {
	show  func() // opens it, with nothing left of the last time
	build func() // makes it, where it can outlive what show was called from
}

// batch says how a transfer or a reconcile went.
func (v *view) batch(res api.OperationBatchResponse, applied string, close func()) {
	t := v.e.T
	if res.FailedCount == 0 {
		v.success(t.T(applied, "count", res.SuccessCount)) //keys: agentChangesApplied transferApplied
		close()
		return
	}
	v.danger(t.T("agentChangesFailed", "success", res.SuccessCount, "failed", res.FailedCount), "")
}

// locator names the item a reconcile or a transfer starts from.
func (v *view) locator(item api.SubAgentResponse) api.ResourceLocatorDto {
	l := api.ResourceLocatorDto{Agent: *item.Agent, Scope: api.InstallScopeDto(scopeOf(item)), Name: item.Name}
	if v.root != "" {
		l.ProjectRoot = &v.root
	}
	return l
}

// globalDestination stands for the global scope among the projects to copy to;
// no project has that path, which is absolute.
const globalDestination = "global"

// destinations are where a copy of source can go: the projects, and from a
// project the global scope in place of that project.
func (v *view) destinations(source api.SubAgentResponse) []logic.Project {
	projects := v.data.Peek().projects
	if scopeOf(source) != "project" {
		return projects
	}
	out := []logic.Project{{Name: v.e.T.T("globalScope"), Path: globalDestination}}
	for _, p := range projects {
		if p.Path != v.root {
			out = append(out, p)
		}
	}
	return out
}

func installed(g group) []string {
	var ids []string
	for _, id := range g.agentIDs() {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func missing(from, in []string) []string {
	return slices.DeleteFunc(slices.Clone(from), func(id string) bool { return slices.Contains(in, id) })
}

func (v *view) manageDialog(key string) dialog {
	t := v.e.T
	open := ui.NewSignal(false)
	type state struct {
		selected *ui.Signal[[]string]
		states   states
		applying *ui.Signal[bool]
	}
	var st state
	current := func() []string {
		g, ok := v.data.Get().group(key)
		if !ok {
			return nil
		}
		return installed(g)
	}
	// changes are what Apply would do.
	changes := func(st state) (add, remove []string) {
		has, chosen := current(), st.selected.Get()
		return missing(chosen, has), missing(has, chosen)
	}
	apply := func(st state) {
		g, ok := v.data.Peek().group(key)
		if !ok || g.primary().Agent == nil || st.applying.Peek() {
			return
		}
		first := g.primary()
		has := installed(g)
		add, remove := missing(st.selected.Peek(), has), missing(has, st.selected.Peek())
		touched := append(slices.Clone(add), remove...)
		st.applying.Set(true)
		st.states.Set(all(touched, agentState{status: pending}))
		confirm := true // the user picked what to uninstall from in this dialog
		req := api.ReconcileRequest{
			Source:  v.locator(first),
			Confirm: &confirm,
		}
		if len(add) > 0 {
			req.Added = &add
		}
		if len(remove) > 0 {
			req.Removed = &remove
		}
		go func() {
			res, err := v.e.API.ReconcileSubAgent(context.Background(), req)
			// A request that failed may have written part of its work.
			v.reread()
			v.e.Post(func() {
				st.applying.Set(false)
				if err != nil {
					v.danger(err.Error(), "")
					st.states.Set(all(touched, agentState{refused, err.Error()}))
					return
				}
				st.states.Set(results(res.Results))
				v.batch(res, "agentChangesApplied", func() { open.Set(false) })
			})
		}()
	}
	show := func() {
		g, ok := v.data.Peek().group(key)
		if !ok {
			return
		}
		st = state{ui.NewSignalFunc(installed(g), slices.Equal[[]string]), newStates(), ui.NewSignal(false)}
		open.Set(true)
	}
	build := func() {
		kit.Modal(open, kit.ModalOptions{Title: t.T("manageAgents"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			st := st
			usable := v.data.Peek().capable(v.scope)
			ui.Column().Style(bodyInset, s.Align(s.Stretch), s.NoShrink(true), s.When(st.applying.Get, s.Opacity(.5))).Children(func() {
				v.agentList(agentList{
					agents: usable, selected: st.selected, states: st.states, disabled: st.applying.Get,
					name: t.T("selectAgentsForSubAgent"), empty: t.T("noTargetAgents"),
					diff: func(id string) string {
						switch chosen, has := slices.Contains(st.selected.Get(), id), slices.Contains(current(), id); {
						case chosen && !has:
							return "adding"
						case !chosen && has:
							return "removing"
						case chosen:
							return "alreadyAdded"
						}
						return "unconfigured"
					},
				})
			})
		}, func() {
			st := st
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(st.applying.Get)
			kit.DynamicOn(st.applying.Get, func(busy bool) {
				label := t.T("applyChanges")
				if busy {
					label = t.T("applying")
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", label, func() { apply(st) }).Disabled(func() bool {
					add, remove := changes(st)
					return st.applying.Get() || len(add)+len(remove) == 0
				})
			})
		})
	}
	return dialog{show, build}
}

type transferState struct {
	scope    *ui.Signal[string] // the chosen project's path
	selected *ui.Signal[[]string]
	states   states
	applying *ui.Signal[bool]
	projects []logic.Project
	// lists is what each project holds, read while the dialog shows.
	lists map[string]*page.Query[[]api.SubAgentResponse]
}

func (st *transferState) loading() bool {
	// Every one is read, so that every one is followed.
	busy := false
	for _, q := range st.lists {
		busy = q.State().Fetching || busy
	}
	return busy
}

// unread is why what the chosen project holds is unknown.
func (st *transferState) unread() error {
	q := st.lists[st.scope.Get()]
	if q == nil {
		return nil
	}
	if s := q.State(); !s.HasData {
		return s.Err
	}
	return nil
}

// there are the agents of the chosen project that have a sub-agent of name.
func (st *transferState) there(name string) []string {
	var ids []string
	if q := st.lists[st.scope.Get()]; q != nil {
		for _, item := range q.State().Data {
			if item.Name == name && item.Agent != nil {
				ids = append(ids, *item.Agent)
			}
		}
	}
	return ids
}

// ready reports that Copy has something to do.
func (st *transferState) ready(name string) bool {
	loading, unread, there, chosen := st.loading(), st.unread(), st.there(name), st.selected.Get()
	return st.scope.Get() != "" && !st.applying.Get() && !loading && unread == nil && len(missing(chosen, there)) > 0
}

func (v *view) transferDialog(key string) dialog {
	t := v.e.T
	open := ui.NewSignal(false)
	st := &transferState{}
	var source api.SubAgentResponse

	transfer := func(st *transferState) {
		if !st.ready(source.Name) {
			return
		}
		path, agents := st.scope.Peek(), slices.Clone(st.selected.Peek())
		req := api.TransferRequest{Source: v.locator(source)}
		for _, agent := range agents {
			to := api.TargetDto{Agent: agent, Scope: api.InstallScopeDtoGlobal}
			if path != globalDestination {
				to.Scope, to.ProjectRoot = api.InstallScopeDtoProject, &path
			}
			req.Destinations = append(req.Destinations, to)
		}
		st.applying.Set(true)
		st.states.Set(all(agents, agentState{status: pending}))
		go func() {
			res, err := v.e.API.TransferSubAgent(context.Background(), req)
			v.e.Queries.SubAgentsWritten()
			if err == nil {
				v.e.Queries.McpsWritten()
				v.e.Queries.EverySkillStale()
			}
			v.e.Post(func() {
				st.applying.Set(false)
				if err != nil {
					v.danger(err.Error(), "")
					// React leaves the rows turning here, unlike in the manage dialog.
					st.states.Set(all(agents, agentState{refused, err.Error()}))
					return
				}
				st.states.Set(results(res.Results))
				v.batch(res, "transferApplied", func() { open.Set(false) })
			})
		}()
	}
	show := func() {
		g, ok := v.data.Peek().group(key)
		if !ok {
			return
		}
		source = g.primary()
		st = &transferState{
			scope: ui.NewSignal(""), selected: ui.NewSignalFunc[[]string](nil, slices.Equal[[]string]),
			states: newStates(), applying: ui.NewSignal(false), projects: v.destinations(source),
			lists: map[string]*page.Query[[]api.SubAgentResponse]{},
		}
		open.Set(true)
	}
	build := func() {
		kit.Modal(open, kit.ModalOptions{Title: t.T("transfer"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			st := st
			for _, p := range st.projects {
				scope, root := "project", p.Path
				if p.Path == globalDestination {
					scope, root = "global", ""
				}
				st.lists[p.Path] = page.Use(v.e, query.SubAgentList(v.e.API, scope, root))
			}
			// While copying, React's line stands outside the body and the footer
			// loses its margin: 8 lies under the line, not the body's 16 and the
			// footer's 20. The body clips, so the buttons take the other 12.
			ui.Column().Style(
				bodyInset, s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true), s.When(st.applying.Get, s.PaddingBottom(0)),
			).Children(func() {
				kit.Text(t.T("transferDescription", "name", source.Name), kit.TextSm, kit.LineSm, kit.Muted)
				if len(st.projects) == 0 {
					kit.Text(t.T("noTransferDestinations"), kit.TextSm, kit.LineSm, kit.Muted)
					return
				}
				v.destination(st, source.Name)
				ui.Show(st.applying.Get, func() {
					kit.Text(t.T("copyingToTargets", "count", len(st.selected.Peek())), kit.TextSm, kit.LineSm, kit.Muted)
				})
			})
		}, func() {
			st := st
			underLine := s.When(st.applying.Get, s.MarginTop(-12))
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Style(underLine)
			copyButton(t.T("transfer"), st.applying.Get, func() { transfer(st) }).
				Disabled(func() bool { return !st.ready(source.Name) }).Style(underLine)
		})
	}
	return dialog{show, build}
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

// destination chooses the project and the agents in it to copy to.
func (v *view) destination(st *transferState, of string) {
	t := v.e.T
	name := func(path string) string {
		if i := slices.IndexFunc(st.projects, func(p logic.Project) bool { return p.Path == path }); i >= 0 {
			return st.projects[i].Name
		}
		return path
	}
	paths := make([]string, len(st.projects))
	for i, p := range st.projects {
		paths[i] = p.Path
	}
	// React spaces these labels with space-y-2, which does nothing to an inline
	// label: what follows sits against it.
	ui.Column().Style(s.Align(s.Stretch)).Children(func() {
		label := kit.Label(t.T("selectDestinationScope"))
		kit.SelectBox(st.scope, paths, kit.SelectOptions{
			Secondary: true, NoMark: true, Name: name, Placeholder: t.T("selectScopePlaceholder"),
		}).LabelledBy(label).AutoFocus()
	})
	// Another destination starts over.
	ui.Watch(st.scope.Get, func(string, string) {
		st.selected.Set(nil)
		st.states.Set(nil)
	})
	kit.DynamicOn(st.scope.Get, func(path string) {
		if path == "" {
			return
		}
		scope := "project"
		if path == globalDestination {
			scope = "global"
		}
		agents := v.data.Peek().capable(scope)
		ui.Column().Style(s.Align(s.Stretch)).Children(func() {
			heading := t.T("selectAgentsForCopy", "destination", name(path))
			kit.Label(heading)
			ui.Column().Style(s.Align(s.Stretch), s.When(st.applying.Get, s.Opacity(.5))).Children(func() {
				type shown struct {
					loading bool
					why     string
				}
				kit.DynamicOn(func() shown {
					d := shown{loading: st.loading()}
					if err := st.unread(); err != nil {
						d.why = err.Error()
					}
					return d
				}, func(d shown) {
					switch {
					case d.loading:
						ui.Row().Style(s.Padding(kit.Space6+kit.Space2, 0), s.Justify(s.Center)).Label(t.T("loadingDestinations")).Children(func() {
							kit.Spin(kit.Icon("ArrowPath", 20, kit.Muted), time.Second)
						})
					case d.why != "":
						// What is installed there is unknown, which is not nothing.
						kit.Notice(kit.NoticeOptions{
							Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: d.why,
							Action: func() {
								kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), func() { st.lists[path].Refetch() })
							},
						})
					default:
						there := func(id string) bool { return slices.Contains(st.there(of), id) }
						v.agentList(agentList{
							agents: agents, selected: st.selected, states: st.states, disabled: st.applying.Get,
							locked: there, name: heading, empty: t.T("noTargetAgents"),
							diff: func(id string) string {
								switch {
								case there(id):
									return "alreadyAdded"
								case slices.Contains(st.selected.Get(), id):
									return "adding"
								}
								return "unconfigured"
							},
						})
					}
				})
			})
		})
	})
}
