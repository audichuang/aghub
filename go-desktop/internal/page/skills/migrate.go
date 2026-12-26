package skills

// The dialog of components/skill-layout-migration-banner.tsx.

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// migration is what the dialog shows: what is outstanding, what the last run
// did and which of the rows are ticked.
type migration struct {
	rows, shown []api.RepairReportDto
	ran, done   bool
	names       []string // what the button sends; nil is one bulk run
	count       int
}

// Migrate previews moving the skills of scope to the new layout, and does it.
func (d *Dialogs) Migrate(scope, projectPath string) {
	e, t := d.e, d.e.T
	pending := ui.NewSignal(false)
	result := ui.NewSignalFunc[*api.RepairResponse](nil, nil)
	// picked is nil until a box is unticked: everything.
	picked := ui.NewSignalFunc[[]string](nil, nil)

	d.show(func(open *ui.Signal[bool]) {
		preview := page.Use(e, query.RepairPreview(e.API, scope, projectPath))
		model := func() migration {
			st := preview.State()
			m := migration{rows: logic.MigrationBannerModel(st.Data, st.HasData && st.Err == nil).Rows}
			m.shown = m.rows
			var last []api.RepairReportDto
			if res := result.Get(); res != nil {
				m.ran, m.done, m.shown, last = true, !res.DryRun, res.Skills, res.Skills
			}
			// Always from what is outstanding: a narrowed re-run must not widen.
			m.names, m.count = logic.RepairScope(m.rows, last, picked.Get())
			return m
		}
		isPicked := func(name string) bool {
			p := picked.Get()
			return p == nil || slices.Contains(p, name)
		}
		toggle := func(name string) {
			next := slices.Clone(picked.Peek())
			if next == nil {
				next = []string{}
				for _, r := range model().rows {
					if !logic.IsBlocked(r) {
						next = append(next, r.Name)
					}
				}
			}
			if i := slices.Index(next, name); i >= 0 {
				next = slices.Delete(next, i, i+1)
			} else {
				next = append(next, name)
			}
			picked.Set(next)
		}
		run := func() {
			m := model()
			if pending.Peek() || m.count == 0 {
				return
			}
			pending.Set(true)
			// A new run drops the last account, as React's mutate() does.
			result.Set(nil)
			go func() {
				res, err := e.API.RepairSkillsNamed(context.Background(), api.RepairRequest{Scope: scope, ProjectRoot: projectPath}, m.names)
				if err != nil {
					// Some skills may have moved before the one that failed.
					e.Queries.RepairFailed()
				} else {
					e.Queries.SkillsWritten()
				}
				e.Post(func() {
					pending.Set(false)
					if err != nil {
						d.toast(kit.StatusDanger, t.T("skillLayoutMigrateFailed", "message", err.Error()))
						return
					}
					// The dialog stays: its rows are the account of what happened.
					result.Set(&res)
					if !res.Refused {
						msg := logic.MigrationToastMessage(res.Skills)
						d.toast(kit.StatusSuccess, t.T(msg.Key, "count", msg.Count, "links", msg.Links, "migrated", msg.Migrated, "linked", msg.Linked, "tidied", msg.Tidied)) //keys: skillLayoutMigratedAndTidied skillLayoutMigrated skillLayoutLinkedAndTidied skillLayoutSummaryLinkedDone skillLayoutSummaryTidiedDone skillLayoutNothingToMigrate
					}
				})
			}()
		}
		kit.IconModal(open, kit.ModalOptions{Title: t.T("skillLayoutMigrateTitle"), Width: dialogWidth, Close: t.T("menu.close")}, "ArrowPath", kit.Warning, func() {
			ui.Column().Style(bodyInset, s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Text(t.T("skillLayoutMigrateExplain"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space3))
				ui.Dynamic(func() {
					st := preview.State()
					// React empties the list, which reads as nothing left to migrate.
					if result.Get() == nil && st.Err != nil && !st.Fetching {
						d.loadFailed(st.Err, func() { preview.Refetch() })
						return
					}
					m := model()
					d.migrationSummary(m, isPicked)
					ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
						for _, row := range m.shown {
							d.migrationRow(row, m.done, isPicked, toggle)
						}
					})
				})
			})
		}, func() {
			kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
			kit.DynamicOn(func() string {
				m := model()
				switch {
				case m.ran:
					return t.T("skillLayoutRunAgain", "count", m.count)
				case logic.MigrationSummary(m.rows).Migrating > 0:
					return t.T("skillLayoutApplyN", "count", m.count)
				}
				return t.T("skillLayoutLinkN", "count", m.count)
			}, func(label string) {
				kit.PendingButton(kit.Primary, 44, "", label, pending.Get, run).Style(s.MinWidth(140)).
					Disabled(func() bool { return pending.Get() || model().count == 0 })
			})
		})
	})
}

func (d *Dialogs) migrationSummary(m migration, isPicked func(string) bool) {
	t := d.e.T
	shown := m.shown
	// Before a run it counts what the button will do.
	if !m.done {
		shown = nil
		for _, r := range m.shown {
			if logic.IsBlocked(r) || isPicked(r.Name) {
				shown = append(shown, r)
			}
		}
	}
	sum := logic.MigrationSummary(shown)
	move, link, tidy := "skillLayoutSummary", "skillLayoutSummaryLinked", "skillLayoutSummaryTidied"
	if m.done {
		move, link, tidy = "skillLayoutSummaryDone", "skillLayoutSummaryLinkedDone", "skillLayoutSummaryTidiedDone"
	}
	ui.Column().Style(
		s.MarginBottom(kit.Space3), s.Padding(kit.Space3), s.Gap(kit.Space1), s.Align(s.Stretch), s.Radius(kit.RadiusSm),
		s.BorderWidth(1), s.BorderColor(kit.Default), s.Background(kit.SurfaceSecondary),
	).Children(func() {
		line := func(text string, color s.Color) ui.Element { return kit.Text(text, kit.TextXS, kit.LineXS, color) }
		if sum.Migrating > 0 && sum.MasterParent != nil {
			line(t.T(move, "count", sum.Migrating, "path", *sum.MasterParent, "links", sum.MigratingLinks), kit.Muted).Style(s.BreakAll(true)) //keys: skillLayoutSummary skillLayoutSummaryDone
		}
		if sum.Linking > 0 {
			line(t.T(link, "count", sum.Linking, "links", sum.LinkingLinks), kit.Muted) //keys: skillLayoutSummaryLinked skillLayoutSummaryLinkedDone
		}
		if sum.Tidying > 0 {
			line(t.T(tidy, "count", sum.Tidying), kit.Muted) //keys: skillLayoutSummaryTidied skillLayoutSummaryTidiedDone
		}
		if sum.Refused > 0 {
			line(t.T("skillLayoutSummaryBlocked", "count", sum.Refused), kit.Danger)
		}
		if len(sum.Fused) > 0 {
			line(t.T("skillLayoutStillShared", "agents", strings.Join(sum.Fused, ", ")), kit.Muted)
		}
	})
}

func (d *Dialogs) migrationRow(row api.RepairReportDto, done bool, isPicked func(string) bool, toggle func(string)) {
	t := d.e.T
	key := "skillRepairOutcome_" + row.Outcome
	if done {
		key = "skillRepairOutcome_done_" + row.Outcome
	}
	outcome := t.T(key) //keys: skillRepairOutcome_conformant skillRepairOutcome_migrated skillRepairOutcome_relinked skillRepairOutcome_reconciled skillRepairOutcome_tidied skillRepairOutcome_refused skillRepairOutcome_failed skillRepairOutcome_done_conformant skillRepairOutcome_done_migrated skillRepairOutcome_done_relinked skillRepairOutcome_done_reconciled skillRepairOutcome_done_tidied skillRepairOutcome_done_refused skillRepairOutcome_done_failed
	facts := logic.MigrationRowFacts(row)
	if facts.Refused {
		ui.Column().Style(s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.3)), s.Align(s.Stretch)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				// HeroUI's modal body is muted, and the names set no color of their own.
				kit.Line(row.Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium), s.Shrink(1))
				kit.Line(outcome, kit.TextXS, kit.LineXS, kit.Danger).Style(s.NoShrink(true))
			})
			if why := deref(row.Reason); why != "" {
				kit.Text(why, kit.TextXS, kit.LineXS, kit.Danger).Style(s.MarginTop(kit.Space2))
			}
			// The command that unsticks the user, verbatim and selectable.
			if fix := deref(row.Fix); fix != "" {
				ui.Column().Style(s.MarginTop(kit.Space1), s.MaxHeight(112), s.Overflow(s.Scroll), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary), s.Align(s.Stretch)).Children(func() {
					kit.Text(fix, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.Font("monospace"), s.BreakAll(true)).Selectable()
				})
			}
		})
		return
	}
	ui.Row().Style(s.Padding(kit.Space1, kit.Space1), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
		if !done {
			box := ui.NewSignal(isPicked(row.Name))
			kit.Checkbox(box, "", kit.CheckOptions{}).Label(row.Name).OnChange(func() { toggle(row.Name) }).
				Style(s.AlignSelf(s.Center))
		}
		kit.Line(row.Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)))
		text := outcome
		if facts.LinkCount > 0 {
			text += " · " + t.T("skillLayoutRowLinks", "count", facts.LinkCount)
		}
		if facts.UnlinkCount > 0 {
			unlinked := "skillLayoutRowUnlinked"
			if done {
				unlinked = "skillLayoutRowUnlinkedDone"
			}
			text += " · " + t.T(unlinked, "count", facts.UnlinkCount) //keys: skillLayoutRowUnlinked skillLayoutRowUnlinkedDone
		}
		kit.Line(text, kit.TextXS, kit.LineXS, kit.Muted).Style(s.NoShrink(true))
	})
}
