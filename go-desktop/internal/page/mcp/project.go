package mcp

// The server panels of a project's page (pages/project/detail.tsx). They are
// this page's, which writes to the global scope alone, so their client puts
// the project on what they send.
//
// shortcut: two things follow from reusing them as they are. Copying a
// server offers the projects, the own one included, and not the global scope,
// and managing agents also offers those that only take global servers (the
// server refuses them). Giving the view a scope and root of its own ends both
// and this rewriting.

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Project shows the servers of one project.
type Project struct {
	e     *page.Env
	root  string
	list  *page.Query[[]api.McpResponse]
	stars *page.Query[[]string]
	empty func()
}

// NewProject is called in the body of the page. empty is drawn where the
// chosen server has gone.
func NewProject(e *page.Env, root string, empty func()) *Project {
	o := query.McpList(e.API, "all", root)
	// As React, of every scope the answer holds only the project's are kept.
	o.Key = append(o.Key, "project")
	fetch := o.Fetch
	o.Fetch = func(ctx context.Context) ([]api.McpResponse, error) {
		all, err := fetch(ctx)
		return slices.DeleteFunc(all, func(m api.McpResponse) bool { return sourceScope(m.Source) != "project" }), err
	}
	return &Project{e: e, root: root, list: page.Use(e, o), stars: page.Use(e, query.StarredMCPs(e.Store)), empty: empty}
}

// Query is the page's read of the servers.
func (p *Project) Query() *page.Query[[]api.McpResponse] { return p.list }

func (p *Project) view() *view {
	client := *p.e.API
	base := client.HTTP.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.HTTP = &http.Client{Transport: projectWrites{base, p.root}}
	return &view{
		e: p.e.Scoped(&client), mcps: p.list, stars: p.stars, search: ui.NewSignal(""), sel: page.NewSelection(),
		multi: ui.NewSignal(false), panel: ui.NewSignal(panel{}),
	}
}

// Show draws the server of key, and its edit form. moved gets the new key when
// an edit changes what the server runs.
func (p *Project) Show(key string, moved func(key string)) {
	v := p.view()
	ui.Watch(v.panel.Get, func(now, before panel) {
		// Leaving the edit form, the page asks for the server it saved.
		if before.kind != "edit" || now.kind != "" {
			return
		}
		at, err := url.Parse(v.e.Router.Location())
		if err == nil && at.Query().Get("server") != key {
			moved(at.Query().Get("server"))
		}
	})
	ui.DynamicOn(v.panel.Get, func(now panel) {
		if now.kind == "edit" {
			v.editPanel(now.key)
			return
		}
		ui.DynamicOn(func() bool { _, ok := v.group(key); return ok }, func(there bool) {
			if !there {
				p.empty()
				return
			}
			v.detail(key)
		})
	})
}

// Create draws the create form, or with imports the JSON import, and calls done
// when it is left.
func (p *Project) Create(imports bool, done func()) {
	v := p.view()
	kind := "create"
	if imports {
		kind = "import"
	}
	v.panel.Set(panel{kind: kind})
	ui.Watch(v.panel.Get, func(now, _ panel) {
		if now.kind != kind {
			done()
		}
	})
	if imports {
		v.importPanel()
		return
	}
	v.createPanel()
}

// projectWrites puts the project on every write of the server panels, as React
// does when it is given a projectPath. A write it does not know is refused, so
// that none goes to the global scope.
type projectWrites struct {
	base http.RoundTripper
	root string
}

func (t projectWrites) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet {
		return t.base.RoundTrip(r)
	}
	r = r.Clone(r.Context())
	_, path, _ := strings.Cut(r.URL.Path, "/api/v1/")
	parts := strings.Split(path, "/")
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodPost && (path == "mcps/reconcile" || path == "mcps/transfer"):
		if err := t.source(r); err != nil {
			return nil, err
		}
		return t.base.RoundTrip(r)
	case r.Method == http.MethodPost && (path == "mcps/batch" || len(parts) == 3 && parts[0] == "agents" && parts[2] == "mcps"):
		q.Set("scope", "project")
	case (r.Method == http.MethodPut || r.Method == http.MethodDelete) &&
		len(parts) == 4 && parts[0] == "agents" && parts[2] == "mcps" && q.Get("scope") == "project":
	default:
		return nil, errors.New("not a project write: " + r.Method + " " + path)
	}
	q.Set("project_root", t.root)
	r.URL.RawQuery = q.Encode()
	return t.base.RoundTrip(r)
}

// source names the project in the body of a reconcile or a transfer.
func (t projectWrites) source(r *http.Request) error {
	raw, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		return err
	}
	// Both bodies start with the source; the rest goes on as it was.
	var body struct {
		Source api.ResourceLocatorDto `json:"source"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return err
	}
	if body.Source.Scope != api.InstallScopeDtoProject {
		return errors.New("not a project write: the source is " + strconv.Quote(string(body.Source.Scope)))
	}
	was, err := api.MarshalBody(body.Source)
	if err != nil {
		return err
	}
	body.Source.ProjectRoot = &t.root
	now, err := api.MarshalBody(body.Source)
	if err != nil {
		return err
	}
	raw = bytes.Replace(raw, was, now, 1)
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	return nil
}
