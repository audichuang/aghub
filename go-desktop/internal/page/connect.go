package page

// The queries of an Env belong to one host, so switching hosts replaces them
// all, as the React app drops its per-host caches.

import (
	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// Switch leaves the host the pages read from for the connection id. Nothing is
// asked of its API until Serve names it. What shows pages has to remake them.
func (e *Env) Switch(id string) {
	e.Queries.Close()
	var queries *query.Client
	queries = query.New(func() {
		e.Post(func() {
			if e.Queries == queries {
				e.seedDisabled()
			}
		})
	})
	e.Queries, e.Connection, e.open, e.disabled = queries, id, nil, nil
	e.sidebar = Open(e, query.SidebarItems(e.Store))
	e.projects = Open(e, query.Projects(e.Store, id))
	e.connections = Open(e, query.Connections(e.Store))
	e.openRoster(false)
	e.Changed()
}

// Serve reads the current connection from client.
func (e *Env) Serve(client *api.Client) {
	client.AskZIP = e.askZIP
	e.API = client
	e.roster.Close()
	e.detected.Close()
	e.openRoster(true)
	e.Changed()
}

func (e *Env) openRoster(on bool) {
	roster, detected := query.AgentList(e.API), query.AgentAvailability(e.API)
	roster.Disabled, detected.Disabled = !on, !on
	e.roster, e.detected = Open(e, roster), Open(e, detected)
}

// ConnectionsState is the read of the stored connections.
func (e *Env) ConnectionsState() query.State[[]logic.Connection] {
	if e.connections == nil {
		return query.State[[]logic.Connection]{}
	}
	return e.connections.State()
}

// seedDisabled opens the disabled selection as Mount does, which only sees the
// roster of the new host if a frame was built between Switch and its answer.
func (e *Env) seedDisabled() {
	if e.disabled == nil && e.roster != nil && e.roster.Observer.State().HasData && e.detected.Observer.State().HasData {
		e.disabled = Open(e, e.disabledQuery())
	}
}
