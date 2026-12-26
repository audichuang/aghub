package skillssh

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// market is /skills-sh: the search and the featured skills (index.tsx).
func market(e *page.Env, locks *installed, in *installer) {
	text := ui.NewSignal("")
	ui.Column().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.MarginBottom(kit.Space5)).Children(func() { title(e, 24, 32) })
		ui.Row().Style(s.MarginTop(kit.Space5)).Children(func() {
			searchRow(e, text, func(q string) { e.Go(searchURL(q)) })
		})
	})
	window := ui.Current().Size()
	ui.ScrollView().Style(s.MarginTop(32), s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		kit.Text(e.T.T("featuredSkills"), kit.TextSm, kit.LineSm, kit.Foreground).
			Style(s.FontWeight(s.Medium), s.MarginBottom(kit.Space1), s.NoShrink(true)).Role(ui.RoleHeading)
		kit.Text(e.T.T("featuredSkillsHint"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space4), s.NoShrink(true))
		locks.notice()
		// Tailwind's md and xl, of the window's width.
		columns := func() int {
			switch w := window.Get().Width; {
			case w >= 1280:
				return 3
			case w >= 768:
				return 2
			}
			return 1
		}
		kit.DynamicOn(columns, func(n int) {
			ui.Box().Style(s.Columns(s.Repeat(n, s.Fr(1))), s.Gap(kit.Space3), s.NoShrink(true)).Children(func() {
				for _, skill := range featured {
					featuredCard(e, locks, in, skill)
				}
			})
		})
	})
}

// featuredCard is components/featured-card.tsx.
func featuredCard(e *page.Env, locks *installed, in *installer, skill logic.FeaturedSkill) {
	card := ui.ButtonBase().Style(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.Start), s.Gap(kit.Space3), s.Padding(kit.Space4),
		s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Border), s.Background(kit.Surface),
		s.Hover(s.Background(kit.SurfaceSecondary)), s.Cursor(s.CursorPointer), s.MinWidth(s.Px(0)),
	).Label(skill.Name)
	card.OnClick(func() { in.show(logic.AsMarketSkill(skill)) })
	card.Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Start), s.Justify(s.SpaceBetween)).Children(func() {
			// The React card's "px-0 py-0" loses to the info card's own padding.
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.PaddingX(kit.Space3), s.PaddingY(10)).Children(func() {
				skillInfo(skill.Name, skill.Source, kit.TextBase, kit.LineBase)
			})
			ui.Show(func() bool { return locks.has(skill.Source, skill.Name) }, func() { installedChip(e) })
		})
		summary := strings.TrimSpace(skill.Summary)
		if summary == "" {
			summary = e.T.T("featuredEmptySummary")
		}
		kit.Text(summary, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MaxLines(2))
	})
}

// skillInfo is the inside of components/skill-info-card.tsx: the name, when
// there is one, over the source. The name has no size of its own in React, so
// each caller passes what it inherits there.
func skillInfo(name, source string, size, line float32) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch), s.MinWidth(s.Px(0))).Children(func() {
		if name != "" {
			kit.Line(name, size, line, kit.Foreground).Style(s.FontWeight(s.Medium))
		}
		ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
			icon := "GlobeAlt"
			if strings.HasPrefix(source, "github/") {
				icon = "GitHub"
			}
			kit.Icon(icon, kit.Space3_5, kit.Muted)
			kit.Line(source, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		})
	})
}
