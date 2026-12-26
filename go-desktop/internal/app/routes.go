package app

// The routes of src/App.tsx.

import (
	"unicode/utf16"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/coverage"
	"github.com/audichuang/aghub/go-desktop/internal/page/inference"
	"github.com/audichuang/aghub/go-desktop/internal/page/mcp"
	"github.com/audichuang/aghub/go-desktop/internal/page/plugins"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillssh"
	"github.com/audichuang/aghub/go-desktop/internal/page/subagents"
)

// route makes the page at r.
func (m *Model) route(r *ui.Route) {
	e := m.env
	// The router gives the keyboard to the page it shows, which a screen reader
	// then reads by this name.
	path := ui.Untrack(e.Router.Path) // the route's own, for as long as it is kept
	r.Title(func() string { return m.pageName(path) })
	switch {
	case r.Match("/skills"):
		m.skillsPage(r)
	case r.Match("/coverage"):
		coverage.View(e, r)
	case r.Match("/mcp"):
		mcp.View(e, r)
	case r.Match("/inference-providers"):
		inference.View(e, r)
	case r.Match("/skills-sh/search"):
		// Too short to search, the page goes back to the market.
		short := func() bool { return len(utf16.Encode([]rune(r.Query("q")))) < 2 }
		ui.Watch(short, func(short, _ bool) {
			if short {
				e.Post(func() { e.Router.Replace("/skills-sh") })
			}
		})
		skillssh.View(e, r)
	case r.Match("/skills-sh"):
		skillssh.View(e, r)
	case r.Match("/cc-plugins"):
		plugins.View(e, r)
	case r.Match("/settings"):
		settings.View(e, r)
	case r.Match("/sub-agents"):
		subagents.View(e, r)
	case r.Match(page.ProjectRoute):
		project.View(e, r)
	default:
		m.toDefaultPage()
	}
}

// pageName is what the sidebar calls the page at path.
func (m *Model) pageName(path string) string {
	for _, x := range logic.SidebarEntries {
		if logic.IsSidebarHrefActive(path, x.Href) {
			return m.t.T(x.LabelKey) //keys: mcpServers inferenceProviders skills coverage skillsSh subAgents claudeCodePlugins
		}
	}
	switch {
	case logic.IsSidebarHrefActive(path, "/settings"):
		return m.t.T("settings")
	case logic.IsSidebarHrefActive(path, page.ProjectRoute):
		return m.t.T("projects")
	}
	return "aghub"
}

// toDefaultPage goes to the first page of the sidebar, once it is read.
func (m *Model) toDefaultPage() {
	href := func() string {
		items, read := m.env.Sidebar()
		if !read {
			return ""
		}
		return logic.DefaultSidebarHref(items)
	}
	ui.Watch(href, func(href, _ string) {
		if href != "" {
			// Not while this page is being made.
			m.env.Post(func() { m.env.Router.Replace(href) })
		}
	})
}
