// Package page is what the pages of the window share: what each one is given
// (Env) and the pieces several of them show.
package page

import (
	"cmp"
	"context"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// ProjectRoute is the one route of the app with a parameter.
const ProjectRoute = "/projects/{id}"

// Env is what every page is given. It is used on the UI thread, Post and Toast
// apart.
type Env struct {
	T       i18n.Table
	API     *api.Client
	Queries *query.Client
	Store   *store.Store
	Router  *ui.Router
	// Connection is the id of the active connection.
	Connection string

	window  *ui.Context
	version *ui.Signal[int]
	asking  *zipAsk // the open question of ZIPDialog
	// questions wait for GuardDialog, the one showing first.
	questions []*question
	open      []func() bool // whether each open query is fetching

	roster      *Query[[]api.AgentInfo]
	detected    *Query[[]api.AgentAvailabilityDto]
	disabled    *Query[[]string]
	sidebar     *Query[[]logic.SidebarItem]
	projects    *Query[[]logic.Project]
	connections *Query[[]logic.Connection]
}

// NewEnv returns the environment of a window reading from client, in the
// language of t, keeping preferences in prefs.
func NewEnv(t i18n.Table, client *api.Client, prefs *store.Store) *Env {
	e := &Env{T: t, API: client, Store: prefs, Router: ui.NewRouter("/"), Connection: logic.LocalConnectionID, version: ui.NewSignal(0)}
	client.AskZIP = e.askZIP
	// As the React app: pages show at once and are made anew each time.
	e.Router.Transition, e.Router.MaxKeepAlive = ui.PageNone, -1
	e.Queries = query.New(func() { e.Post(nil) })
	return e
}

// Mount starts what every page needs. The window's view calls it once, before
// anything that reads the environment.
func (e *Env) Mount() {
	e.window = ui.Current()
	e.sidebar = Use(e, query.SidebarItems(e.Store))
	e.projects = Use(e, query.Projects(e.Store, e.Connection))
	e.connections = Use(e, query.Connections(e.Store))
	e.roster = Use(e, query.AgentList(e.API))
	e.detected = Use(e, query.AgentAvailability(e.API))
	// The selection is seeded from the roster and what is detected, so it
	// waits for both: a failed one would seed an empty world.
	kit.DynamicOn(func() bool { return e.roster.State().HasData && e.detected.State().HasData }, func(ready bool) {
		if ready {
			e.disabled = Use(e, e.disabledQuery())
		}
	})
}

// Version follows every change of what the environment and its queries hold.
func (e *Env) Version() int { return e.version.Get() }

// Changed remakes what follows Version.
func (e *Env) Changed() { e.version.Set(e.version.Peek() + 1) }

// Post runs fn, which may be nil, on the UI thread and then remakes what
// follows Version. Any goroutine may call it.
func (e *Env) Post(fn func()) {
	if e.window == nil {
		return
	}
	e.window.Post(func() {
		if fn != nil {
			fn()
		}
		e.Changed()
	})
}

// Go shows the page at path, which may carry a query.
func (e *Env) Go(path string) { e.Router.Push(path) }

// Toast shows a toast. Any goroutine may call it.
func (e *Env) Toast(o kit.ToastOptions) {
	e.Post(func() { kit.ShowToast(e.window, o) })
}

// Query is one query as a page reads it: State follows its changes.
type Query[T any] struct {
	*query.Observer[T]
	e        *Env
	fetching func() bool
}

// State reads the query, and follows it.
func (q *Query[T]) State() query.State[T] {
	q.e.Version()
	return q.Observer.State()
}

// Close ends the page's interest in the query.
func (q *Query[T]) Close() {
	q.Observer.Close()
	q.fetching = nil
}

// Open observes o until Close.
func Open[T any](e *Env, o query.Options[T]) *Query[T] {
	q := &Query[T]{Observer: query.Observe(e.Queries, o), e: e}
	q.fetching = func() bool { return q.Observer.State().Fetching }
	// Closed ones are dropped here, so the list does not grow without end.
	e.open = slices.DeleteFunc(e.open, func(f func() bool) bool { return f == nil })
	e.open = append(e.open, func() bool { return q.fetching != nil && q.fetching() })
	return q
}

// Use observes o for as long as what is being made shows. Call it in a page's
// own body or a ui.DynamicOn, never in a ui.Dynamic: that would open it anew at
// every change, and each opening fetches again.
func Use[T any](e *Env, o query.Options[T]) *Query[T] {
	q := Open(e, o)
	ui.OnCleanup(q.Close)
	return q
}

// Busy reports that a query on screen is being fetched.
func (e *Env) Busy() bool {
	return slices.ContainsFunc(e.open, func(fetching func() bool) bool { return fetching() })
}

// Agents is providers/agent-availability.tsx.
type Agents struct {
	Info []api.AgentInfo
	List []logic.AvailableAgent // once Loaded
	// Loaded: the roster, what is detected and the selection have answered.
	Loaded bool
	// Err is why one of them never answered.
	Err error
}

// Usable reports that the agent is detected and not switched off.
func (a Agents) Usable(id string) bool {
	return slices.ContainsFunc(a.List, func(x logic.AvailableAgent) bool { return x.ID == id && x.IsUsable })
}

// UsableInfo lists the usable agents in the roster's order.
func (a Agents) UsableInfo() []api.AgentInfo {
	var out []api.AgentInfo
	for _, x := range a.List {
		if x.IsUsable {
			out = append(out, x.AgentInfo)
		}
	}
	return out
}

// Name is what an agent is called, its id when unknown.
func (a Agents) Name(id string) string { return logic.AgentDisplayName(id, a.Info) }

func unanswered[T any](s query.State[T]) error {
	if s.HasData {
		return nil
	}
	return s.Err
}

// Agents reads what is known of the agents, and follows it.
func (e *Env) Agents() Agents {
	if e.roster == nil {
		return Agents{}
	}
	roster, detected := e.roster.State(), e.detected.State()
	var off query.State[[]string]
	if e.disabled != nil {
		off = e.disabled.State()
	}
	a := Agents{Info: roster.Data, Err: cmp.Or(unanswered(roster), unanswered(detected), unanswered(off))}
	if a.Loaded = roster.HasData && detected.HasData && off.HasData; a.Loaded {
		a.List = logic.MergeAvailability(roster.Data, detected.Data, off.Data)
	}
	return a
}

func (e *Env) disabledQuery() query.Options[[]string] {
	var known, available []string
	for _, a := range e.roster.Observer.State().Data {
		known = append(known, a.ID)
	}
	for _, a := range e.detected.Observer.State().Data {
		if a.IsAvailable {
			available = append(available, a.ID)
		}
	}
	return query.DisabledAgents(e.Connection, func(ctx context.Context) ([]string, error) {
		return logic.LoadDisabledAgents(e.Store.DisabledAgentsSource(ctx, e.API, e.Connection, known, available))
	})
}

// RetryAgents asks again for everything the agents are made of.
func (e *Env) RetryAgents() {
	e.Queries.Invalidate(query.Key{"agents"}, true)
	e.Queries.Invalidate(query.Key{"disabledAgents"}, true)
}

// Sidebar is the user's order and visibility of the sidebar, the default one
// until read or when it cannot be; read reports that the file answered.
func (e *Env) Sidebar() (items []logic.SidebarItem, read bool) {
	s := e.sidebar.State()
	if !s.HasData {
		return logic.DefaultSidebarItems(), s.Err != nil
	}
	return s.Data, true
}

// Projects are the projects added on this connection.
func (e *Env) Projects() []logic.Project { return e.projects.State().Data }

// Connections are this machine and the stored remotes.
func (e *Env) Connections() []logic.Connection {
	return logic.MergeConnections(e.connections.State().Data)
}
