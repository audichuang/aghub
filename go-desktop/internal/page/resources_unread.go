package page

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// ShowOr is Show, with unread in place of the words that the project has
// nothing while failed, which is followed, reports that some of it could not be
// read.
func (r *Resources) ShowOr(failed func() bool, unread func()) {
	kit.DynamicOn(func() bool {
		d, _, mcps, skills, subAgents := r.parts()
		return failed() && !d.Loading && len(mcps)+len(skills)+len(subAgents) == 0
	}, func(nothing bool) {
		if !nothing {
			r.Show()
			return
		}
		ui.Column().Style(
			s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
		).Children(func() {
			SearchHeader(r.Query, r.Env.T.T("searchResources"), r.actions)
			ui.Column().Style(s.Padding(kit.Space6, kit.Space3), s.Align(s.Center)).Children(unread)
		})
	})
}
