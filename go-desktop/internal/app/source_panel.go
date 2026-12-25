package app

// What the right panel shows for ?source=, as pages/settings/skills.tsx.

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
)

// sourceState is what the source view shows: "loading", "failed", "missing" or
// the row.
type sourceState struct {
	kind string
	row  skillimport.SourceRow
}

// sourceRow is the row of the page's scope that value names.
func (m *Model) sourceRow(value string) (skillimport.SourceRow, bool) {
	if m.q == nil {
		return skillimport.SourceRow{}, false
	}
	r := logic.ResolveSourceRow(m.q.sources.State().Data.Sources, value)
	if r == nil {
		return skillimport.SourceRow{}, false
	}
	row := skillimport.SourceRow{
		Source: r.Source, SourceURL: r.SourceURL, SourceType: r.SourceType, IsPrivate: r.IsPrivate,
		Scope: m.scope.scope,
	}
	if m.scope.scope == "project" {
		row.ProjectRoot = m.scope.path
		projects := m.env.Projects()
		if i := slices.IndexFunc(projects, func(p logic.Project) bool { return p.Path == m.scope.path }); i >= 0 {
			row.ProjectName = projects[i].Name
		}
	}
	return row, true
}

// selectedSource is the source whose group header the list highlights.
func (m *Model) selectedSource() string {
	row, _ := m.sourceRow(m.source.Get())
	return row.Source
}

func (m *Model) sourceView(coordinate string) sourceState {
	m.version.Get()
	list := m.q.sources.State()
	switch {
	case list.Loading():
		return sourceState{kind: "loading"}
	case list.Err != nil:
		return sourceState{kind: "failed"}
	}
	if row, ok := m.sourceRow(coordinate); ok {
		return sourceState{"row", row}
	}
	return sourceState{kind: "missing"}
}

func (m *Model) sourcePanel(coordinate string, importing bool) {
	kit.DynamicOn(func() sourceState { return m.sourceView(coordinate) }, func(v sourceState) {
		note := func(text string) {
			kit.Centered().Children(func() { kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted) })
		}
		switch {
		case v.kind == "loading":
			kit.Centered().Children(func() { kit.Spinner(32) })
		case v.kind == "failed":
			ui.Column().Role(ui.RoleAlert).Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
				note(m.t.T("sourceListLoadFailed"))
			})
		case v.kind == "missing":
			note(m.t.T("sourceNotInCurrentScope"))
		case importing:
			skillimport.ImportGitPanel(m.env, skillimport.GitOptions{
				ProjectPath: v.row.ProjectRoot, InitialURL: v.row.SourceURL,
				OnDone: func() {
					m.importing = false
					m.env.Queries.SourcesChanged()
					m.changed()
				},
			})
		default:
			skillimport.SourceDetail(m.env, skillimport.SourceOptions{Row: v.row, OnImport: func() {
				m.importing = true
				m.changed()
			}})
		}
	})
}
