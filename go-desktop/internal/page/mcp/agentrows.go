package mcp

// components/agent-list.tsx.

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// result is how an operation went for one agent: "", "pending", "success" or
// "error" with its reason.
type result struct{ status, why string }

// agentRow is one agent to check. change says what checking it would do:
// "adding", "removing", "installed" or "unconfigured".
func (v *view) agentRow(a api.AgentInfo, checked *ui.Signal[bool], disabled func() bool, outcome func() result, change func() string) ui.Element {
	t := v.e.T
	// A check box hides what it holds from assistive technology, so the state
	// under the name is told as its description.
	var state ui.Element
	row := kit.CheckboxRow(checked, a.DisplayName, kit.SurfaceSecondary, func() {
		page.AgentIcon(a.ID, a.DisplayName, page.IconSM, false)
		ui.Column().Style(
			s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space0_5), s.Align(s.Start),
			// HeroUI fades the texts of a disabled row once more.
			s.When(disabled, s.Opacity(.5)),
		).Children(func() {
			kit.Text(a.DisplayName, kit.TextSm, kit.LineSm, kit.Foreground)
			type shown struct {
				result
				change string
			}
			state = ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Start))
			state.Children(func() {
				kit.DynamicOn(func() shown { return shown{outcome(), change()} }, func(now shown) {
					line := func(text string, color s.Color) { kit.Text(text, kit.TextXS, kit.LineXS, color) }
					switch {
					case now.status == "pending":
						kit.Spin(kit.Icon("ArrowPath", 14, kit.Muted), time.Second).Label(t.T("applying")).Style(s.AlignSelf(s.Start))
					case now.status == "success":
						kit.Icon("CheckCircle", 14, kit.Success).Role(ui.RoleImage).Label(t.T("done")).Style(s.AlignSelf(s.Start))
					case now.status == "error":
						kit.Icon("XCircle", 14, kit.Danger).Role(ui.RoleImage).Label(t.T("unknownError")).Style(s.AlignSelf(s.Start))
						line(now.why, kit.Danger)
					case now.change == "adding":
						line("+ "+t.T("adding"), kit.Success)
					case now.change == "removing":
						line("− "+t.T("removing"), kit.Danger)
					case now.change == "installed":
						line(t.T("alreadyAdded"), kit.Muted)
					default:
						line(t.T("unconfigured"), kit.Muted)
					}
				})
			})
		})
	})
	row.DescribedBy(state)
	row.Disabled(disabled)
	return row
}

// agentRows lists rows under an accessible name.
func agentRows(label string, body func()) {
	// HeroUI's checkbox group gives every row mt-4 on top of the list's gap-0.5.
	ui.Column().Style(s.PaddingTop(kit.Space4), s.Gap(kit.Space4+kit.Space0_5), s.Align(s.Stretch)).
		Role(ui.RoleGroup).Label(label).Children(body)
}

// capableIn are the usable agents that take servers in scope.
func (v *view) capableIn(scope string, also func(api.AgentInfo) bool) []api.AgentInfo {
	return slices.DeleteFunc(v.e.Agents().UsableInfo(), func(a api.AgentInfo) bool {
		return !supports(a, scope) || also != nil && !also(a)
	})
}
