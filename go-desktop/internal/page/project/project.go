// Package project is a project's page (pages/project/detail.tsx),
// /projects/{id}, filtered by ?resource= and ?type=.
package project

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// View makes the page of the project named by the route.
func View(e *page.Env, r *ui.Route) {
	id := r.Param("id")
	ui.Column().Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			projects := e.Projects()
			i := slices.IndexFunc(projects, func(p logic.Project) bool { return p.ID == id })
			if i >= 0 {
				kit.Line(projects[i].Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Padding(kit.Space3))
			}
		})
		page.NotPorted(e, "projects")
	})
}

// CreateDialog is CreateProjectDialog of edit-project-dialog.tsx, shown while
// open is true. The sidebar's "+" opens it.
func CreateDialog(e *page.Env, open *ui.Signal[bool]) {
	kit.Modal(open, kit.ModalOptions{Title: e.T.T("addProject"), Close: e.T.T("menu.close")}, func() {
		ui.Text("Not ported yet")
	}, nil)
}
