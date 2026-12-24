// Package project is a project's page (pages/project/detail.tsx),
// /projects/{id}, filtered by ?resource= and ?type=.
package project

import (
	"net/url"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/mcp"
	"github.com/audichuang/aghub/go-desktop/internal/page/subagents"
)

// View makes the page of the project named by the route.
func View(e *page.Env, r *ui.Route) {
	id := r.Param("id")
	list := page.Use(e, query.Projects(e.Store, e.Connection))
	type found struct {
		known, there bool
		project      logic.Project
		failure      string
	}
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(func() found {
			st := list.State()
			f := found{known: st.HasData}
			if i := slices.IndexFunc(st.Data, func(p logic.Project) bool { return p.ID == id }); i >= 0 {
				f.there, f.project = true, st.Data[i]
			}
			if !st.HasData && st.Err != nil && !st.Fetching {
				f.failure = st.Err.Error()
			}
			return f
		}, func(f found) {
			switch {
			case f.there:
				show(e, r, f.project)
			case f.failure != "":
				failed(e, f.failure, list.Refetch)
			case !f.known:
				kit.Centered().Children(func() { kit.Spinner(32) })
			default:
				kit.Centered().Children(func() {
					kit.Text(e.T.T("projectNotFound"), kit.TextSm, kit.LineSm, kit.Muted)
				})
			}
		})
	})
}

// failed says why nothing can be shown, and offers to read it again.
func failed(e *page.Env, why string, retry func()) {
	ui.Column().Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
		kit.ErrorState(kit.ErrorLabels{
			Title: e.T.T("errorBoundaryTitle"), Description: why,
			Retry: e.T.T("retry"), Details: e.T.T("errorBoundaryDetailsToggle"),
		}, why, retry)
	})
}

// detail is the page of one project.
type detail struct {
	e       *page.Env
	r       *ui.Route
	project logic.Project

	mcp                        *mcp.Project
	sub                        *subagents.Project
	skills                     *page.Query[[]api.SkillResponse]
	lock                       *page.Query[api.ProjectSkillLockResponse]
	starredSkills, starredMcps *page.Query[[]string]

	search           *ui.Signal[string]
	mode             *ui.Signal[string] // the create or import panel, "" for none
	mcpSel, skillSel *page.Selection
	multi            *ui.Signal[bool]
	bulkOpen         *ui.Signal[bool]
}

func show(e *page.Env, r *ui.Route, project logic.Project) {
	d := &detail{
		e: e, r: r, project: project,
		search: ui.NewSignal(""), mode: ui.NewSignal(""), mcpSel: page.NewSelection(), skillSel: page.NewSelection(),
		multi: ui.NewSignal(false), bulkOpen: ui.NewSignal(false),
	}
	d.mcp = mcp.NewProject(e, project.Path, d.nothing)
	d.sub = subagents.NewProject(e, project.Path, d.nothing)
	d.skills = page.Use(e, query.SkillList(e.API, "all", project.Path))
	d.lock = page.Use(e, query.ProjectSkillLock(e.API, project.Path))
	d.starredSkills = page.Use(e, query.StarredSkills(e.Store))
	d.starredMcps = page.Use(e, query.StarredMCPs(e.Store))

	// Outside the multi-select mode what is checked is what is shown.
	follow := func() {
		if d.multi.Peek() {
			return
		}
		kind, key := r.Query("type"), r.Query("resource")
		sync := func(sel *page.Selection, of string) {
			switch {
			case kind == of && key != "":
				sel.Set(key)
			// A click that chose several stays checked, as it has no address.
			case len(sel.Keys()) < 2:
				sel.Set()
			}
		}
		sync(d.mcpSel, "mcp")
		sync(d.skillSel, "skill")
	}
	ui.Untrack(func() bool { follow(); return true })
	ui.Watch(func() string { return r.Query("type") + "\x00" + r.Query("resource") }, func(string, string) { follow() })
	ui.Watch(d.multi.Get, func(on, was bool) {
		switch {
		case on && !was:
			d.mode.Set("")
		case !on && was:
			d.mcpSel.Set()
			d.skillSel.Set()
			follow()
		}
	})

	ui.DynamicOn(func() string {
		if st := d.state(); st.missing {
			return st.err.Error()
		}
		return ""
	}, func(why string) {
		// A read that left nothing is not shown as a project with nothing.
		if why != "" {
			failed(d.e, why, func() {
				d.e.RetryAgents()
				d.refetch()
			})
			return
		}
		d.banner()
		ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			d.list()
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(d.panel)
		})
		d.bulkDelete()
	})
}

// choose puts the resource on show in the address.
func (d *detail) choose(key, kind string) {
	at := "/projects/" + url.PathEscape(d.project.ID)
	if key != "" {
		at += "?" + url.Values{"resource": {key}, "type": {kind}}.Encode()
	}
	d.e.Router.Replace(at)
}

// reads are the three lists of the page, by what a retry and a refresh need.
func (d *detail) reads() []interface{ Refetch() } {
	return []interface{ Refetch() }{d.mcp.Query(), d.skills, d.sub.Query()}
}

func (d *detail) refetch() {
	for _, q := range d.reads() {
		q.Refetch()
	}
}

type readState struct {
	loading, fetching bool
	// err is the first failure; missing reports that it left nothing to show.
	err     error
	missing bool
}

func read[T any](all *readState, q *page.Query[T]) {
	st := q.State()
	all.fetching = all.fetching || st.Fetching
	switch {
	case st.Err != nil && !st.Fetching:
		if all.err == nil {
			all.err = st.Err
		}
		all.missing = all.missing || !st.HasData
	case !st.HasData:
		all.loading = true
	}
}

func (d *detail) state() readState {
	var all readState
	read(&all, d.mcp.Query())
	read(&all, d.skills)
	read(&all, d.sub.Query())
	switch a := d.e.Agents(); {
	case a.Err != nil:
		all.err, all.missing = a.Err, true
	case !a.Loaded:
		all.loading = true
	}
	return all
}

// projectOnly keeps what the project itself has, of an answer of every scope.
func projectOnly[T any](all []T, source func(T) *api.ConfigSource) []T {
	var out []T
	for _, x := range all {
		if from := source(x); from != nil && *from == api.ConfigSourceProject {
			out = append(out, x)
		}
	}
	return out
}

func (d *detail) mcps() []api.McpResponse { return d.mcp.Query().State().Data }

func (d *detail) projectSkills() []api.SkillResponse {
	return projectOnly(d.skills.State().Data, func(x api.SkillResponse) *api.ConfigSource { return x.Source })
}

func (d *detail) data() page.ResourceData {
	st := d.state()
	sources := map[string]string{}
	for _, entry := range d.lock.State().Data.Skills {
		sources[entry.Name] = entry.Source
	}
	data := page.ResourceData{
		Sources: sources, StarredSkills: d.starredSkills.State().Data, StarredMcps: d.starredMcps.State().Data,
		Loading: st.loading && !st.missing, Refreshing: st.fetching,
	}
	if !data.Loading {
		data.Mcps, data.Skills = d.mcps(), d.projectSkills()
		data.SubAgents = projectOnly(d.sub.Query().State().Data, func(x api.SubAgentResponse) *api.ConfigSource { return x.Source })
	}
	return data
}

func (d *detail) list() {
	open := func(mode string) { d.mode.Set(mode) }
	list := &page.Resources{
		Env: d.e, Query: d.search, Data: d.data, Mcps: d.mcpSel, Skills: d.skillSel, MultiSelect: d.multi,
		SelectionChanged: d.selected,
		SubAgent: func() string {
			if d.r.Query("type") != "sub-agent" {
				return ""
			}
			return d.r.Query("resource")
		},
		OnSelectSubAgent: func(key string) {
			d.choose(key, "sub-agent")
			d.mcpSel.Set()
			d.skillSel.Set()
			d.mode.Set("")
		},
		OnCreateMcp: func(kind string) {
			open(map[string]string{"manual": "create-mcp", "import": "import-mcp"}[kind])
		},
		OnCreateSkill: func(kind string) {
			open(map[string]string{"local": "create-skill", "import": "import-skill", "github": "import-github-skill"}[kind])
		},
		OnCreateSubAgent: func() { open("create-sub-agent") },
		OnRefresh:        d.refetch,
		OnDelete:         func() { d.bulkOpen.Set(true) },
		OnViewSource: func(source string) {
			d.e.Go("/skills?" + url.Values{"scope": {"project:" + d.project.Path}, "source": {source}}.Encode())
		},
	}
	list.Show()
}

// selected follows a click on a server or a skill, kind saying which.
func (d *detail) selected(kind string) {
	d.mode.Set("")
	sel, other := d.mcpSel, d.skillSel
	if kind == "skill" {
		sel, other = other, sel
	}
	if d.multi.Peek() {
		if len(d.mcpSel.Keys())+len(d.skillSel.Keys()) == 0 {
			d.multi.Set(false)
		}
		return
	}
	// React keeps the other list's choice unseen, and checks it again in the
	// multi-select mode, where it can then be deleted by surprise.
	other.Set()
	if keys := sel.Keys(); len(keys) == 1 {
		d.choose(keys[0], kind)
	} else {
		d.choose("", "")
	}
}

type panelKey struct {
	mode, kind, key string
	// waiting is that not everything is read yet.
	waiting bool
}

func (d *detail) panelKey() panelKey {
	if d.state().loading {
		return panelKey{waiting: true}
	}
	return panelKey{mode: d.mode.Get(), kind: d.r.Query("type"), key: d.r.Query("resource")}
}

func (d *detail) panel() {
	// A refetch that failed leaves what was read; say so over it.
	ui.DynamicOn(func() string {
		if st := d.state(); st.err != nil {
			return st.err.Error()
		}
		return ""
	}, func(why string) {
		if why == "" {
			return
		}
		ui.Column().Style(s.Padding(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusDanger, Title: d.e.T.T("errorBoundaryTitle"), Description: why,
				Trailing: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", d.e.T.T("retry"), d.refetch) },
			})
		})
	})
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(d.panelKey, d.show)
	})
}

func (d *detail) show(k panelKey) {
	done := func() { d.mode.Set("") }
	// React makes the sub-agent panels anew each time they show.
	if k.mode != "create-sub-agent" && (k.mode != "" || k.kind != "sub-agent") {
		d.sub.Leave()
	}
	switch {
	case k.waiting:
		d.nothing()
	case k.mode == "create-mcp":
		d.mcp.Create(false, done)
	case k.mode == "import-mcp":
		d.mcp.Create(true, done)
	case k.mode == "create-sub-agent":
		d.sub.Create(done)
	case k.mode != "":
		d.skillPanel()
	case k.kind == "mcp" && k.key != "":
		d.mcp.Show(k.key, func(key string) { d.choose(key, "mcp") })
	case k.kind == "skill" && k.key != "":
		ui.DynamicOn(func() bool {
			return slices.ContainsFunc(d.projectSkills(), func(x api.SkillResponse) bool { return x.Name == k.key })
		}, func(there bool) {
			if there {
				d.skillPanel()
			} else {
				d.nothing()
			}
		})
	case k.kind == "sub-agent" && k.key != "":
		d.sub.Show(k.key, func(key string) { d.choose(key, "sub-agent") })
	default:
		d.nothing()
	}
}

// skillPanel is where the skill's detail and the create and import panels go.
// shortcut: those are part of the skills page, which does not offer them to
// other pages yet; call them from here once it does.
func (d *detail) skillPanel() { page.NotPorted(d.e, "skills") }

// nothing is shown while nothing is chosen.
func (d *detail) nothing() {
	kit.Centered().Style(s.Gap(kit.Space3)).Children(func() {
		ui.Column().Style(
			s.Width(64), s.Height(64), s.Radius(32), s.Align(s.Center), s.Justify(s.Center),
			s.Background(kit.SurfaceSecondary),
		).Children(func() { kit.Icon("Folder", 32, kit.Muted) })
		ui.Column().Style(s.Align(s.Center), s.Gap(kit.Space1), s.MaxWidth(384)).Children(func() {
			ui.Text(d.project.Name).Role(ui.RoleHeading).Level(3).Style(
				s.FontSize(18), s.FixedLineHeight(28), s.FontWeight(s.Semibold), s.TextColor(kit.Foreground),
				s.TextAlign(s.Center),
			)
			kit.Text(d.e.T.T("selectResourceToView"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
		})
	})
}
