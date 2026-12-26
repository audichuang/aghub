package skillimport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// skillList is the bordered list the rows of a section stand in.
func skillList(body func()) {
	ui.Column().Style(
		s.BorderWidth(1), s.BorderColor(kit.Border), s.Radius(kit.Radius), s.Overflow(s.Clip), s.Align(s.Stretch),
	).Role(ui.RoleList).Children(body)
}

// sourceRow is SourceSkillRow.
type sourceRow struct {
	skill api.SourceSkillDiff
	// expanded is the path of the row whose description is shown whole.
	expanded *ui.Signal[string]
	action   func() // may be nil
	// selected, with its toggle, puts a check box in front; nil has none.
	selected       func() bool
	toggle         func()
	locked         func() bool // the check box takes no press
	muted, reasons bool
	first          bool
}

// row draws one; url and gitRef lead to the skill's page on GitHub.
func (s2 sourceRow) draw(v *sourceView, gitRef string) {
	t := v.e.T
	skill := s2.skill
	row := ui.Row().Style(
		s.Gap(kit.Space3), s.Align(s.Center), s.Padding(10, kit.Space3), s.Hover(s.Background(kit.SurfaceSecondary.Alpha(.7))),
	).Role(ui.RoleListItem).Label(skill.Name)
	if !s2.first {
		row.Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border))
	}
	row.Children(func() {
		if s2.toggle != nil {
			checked := ui.NewSignal(s2.selected())
			ui.Watch(s2.selected, func(on, _ bool) { checked.Set(on) })
			ui.Watch(checked.Get, func(on, _ bool) {
				if on != s2.selected() {
					s2.toggle()
				}
			})
			kit.Checkbox(checked, "", kit.CheckOptions{Secondary: true}).Label(t.T("sourceSelectSkill", "name", skill.Name)).Style(s.AlignSelf(s.Center)).Disabled(s2.locked)
		}
		open := func() bool { return s2.expanded.Get() == skill.SkillPath }
		text := ui.ButtonBase().Expanded(open).OnClick(func() {
			if s2.expanded.Peek() == skill.SkillPath {
				s2.expanded.Set("")
				return
			}
			s2.expanded.Set(skill.SkillPath)
		})
		text.Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start), s.Cursor(s.CursorPointer), s.Radius(kit.RadiusSm))
		if skill.Edited {
			text.Description(t.T("guardEditedTooltip"))
		}
		text.Label(skill.Name).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch), s.Gap(kit.Space0_5)).Children(func() {
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
					color := kit.Foreground
					if s2.muted {
						color = kit.Muted
					}
					kit.Line(skill.Name, kit.TextSm, kit.LineSm, color).Style(s.FontWeight(s.Medium), s.Shrink(1), s.MinWidth(s.Px(0)))
					if skill.Version != nil && *skill.Version != "" {
						kit.StatusChip("v"+*skill.Version, kit.StatusDefault, kit.ChipSecondary)
					}
					if skill.Edited {
						page.EditedMark(t)
					}
					kit.Line(skill.SkillPath, 11, kit.LineXS, kit.Muted.Alpha(.8)).Style(s.Font("monospace"), s.Shrink(1), s.MinWidth(s.Px(0)))
				})
				detail := skill.SkillPath
				if skill.Description != nil && *skill.Description != "" {
					detail = *skill.Description
				}
				kit.DynamicOn(open, func(open bool) {
					if open {
						kit.Text(detail, kit.TextXS, 20, kit.Muted)
						return
					}
					kit.Line(detail, kit.TextXS, 20, kit.Muted)
				})
				if s2.reasons && skill.Reason != nil && *skill.Reason != "" {
					kit.Text(said(*skill.Reason), kit.TextXS, kit.LineXS, kit.Muted)
				}
				if skill.State == api.SourceSkillStateDtoRenamed && skill.PreviousName != nil {
					kit.Text(t.T("sourceRenamedHint", "oldName", *skill.PreviousName, "newName", skill.Name), kit.TextXS, kit.LineXS, kit.Warning)
				}
			})
		})
		if address := logic.SourceSkillURL(v.coordinate, skill.SkillPath, gitRef); address != "" && skill.State != api.SourceSkillStateDtoRemoved {
			link := ui.ButtonBase().Role(ui.RoleLink).OnClick(func() { openURL(v.e, address, t.T("sourceViewSkillFailed")) })
			link.Style(
				s.Gap(kit.Space1), s.Align(s.Center), s.Padding(kit.Space1, kit.Space2), s.Radius(kit.RadiusSm), s.NoShrink(true),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(kit.SurfaceSecondary)),
			).Label(t.T("sourceViewSkillLabel", "name", skill.Name))
			link.Children(func() {
				kit.Icon("ArrowTopRightOnSquareOutline", 14, kit.Accent)
				kit.Line(t.T("sourceViewSkill"), kit.TextXS, kit.LineXS, kit.Accent)
			})
		}
		if s2.action != nil {
			s2.action()
		}
	})
}
