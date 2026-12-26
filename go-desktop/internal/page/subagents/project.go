package subagents

// The sub-agent parts of a project's page (pages/project/detail.tsx).

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Project shows the sub-agents of one project. It reads them itself, so its
// list is the one the page draws.
type Project struct{ v *view }

// NewProject is called in the body of the page. empty is drawn where the
// chosen sub-agent has gone.
func NewProject(e *page.Env, root string, empty func()) *Project {
	v := newView(e, "project", root)
	v.empty = empty
	return &Project{v}
}

// Query is the page's read of the sub-agents, of every scope.
func (p *Project) Query() *page.Query[[]api.SubAgentResponse] { return p.v.list }

// Show draws the detail of the sub-agent of key, and its edit form. moved gets
// the new key when an edit changes it, "" when it is deleted from here.
func (p *Project) Show(key string, moved func(key string)) {
	p.v.panel.Set(panel{detailPanel, key})
	ui.Watch(p.v.panel.Get, func(now, _ panel) {
		switch {
		case now.kind == emptyPanel:
			moved("")
		case now.kind == detailPanel && now.key != key:
			moved(now.key)
		}
	})
	p.v.panelColumn()
}

// Create draws the create form and calls done when it is left.
func (p *Project) Create(done func()) {
	p.v.panel.Set(panel{kind: createPanel})
	ui.Watch(p.v.panel.Get, func(now, _ panel) {
		if now.kind != createPanel {
			done()
		}
	})
	p.v.panelColumn()
}

// Leave forgets what Show or Create drew, when the page shows something else.
func (p *Project) Leave() { p.v.panel.Set(panel{}) }
