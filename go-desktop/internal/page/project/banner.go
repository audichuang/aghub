package project

// components/skill-layout-migration-banner.tsx, the alert variant.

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

// migration is the state of the review dialog.
type migration struct {
	d    *detail
	open *ui.Signal[bool]
	// picked is nil until a box is unticked.
	picked  *ui.Signal[[]string]
	result  *ui.Signal[*api.RepairResponse]
	pending *ui.Signal[bool]
	preview *page.Query[api.RepairResponse]
}

func (m *migration) rows() []api.RepairReportDto {
	st := m.preview.State()
	return logic.MigrationBannerModel(st.Data, st.HasData && st.Err == nil).Rows
}

func (m *migration) scope() (names []string, count int) {
	var last []api.RepairReportDto
	if r := m.result.Get(); r != nil {
		last = r.Skills
	}
	return logic.RepairScope(m.rows(), last, m.picked.Get())
}

func (d *detail) banner() {
	t := d.e.T
	m := &migration{
		d: d, open: ui.NewSignal(false), pending: ui.NewSignal(false),
		picked:  ui.NewSignalFunc[[]string](nil, func(a, b []string) bool { return false }),
		result:  ui.NewSignal[*api.RepairResponse](nil),
		preview: page.Use(d.e, query.RepairPreview(d.e.API, "project", d.project.Path)),
	}
	type shown struct {
		title, hint, failure string
		count                int
	}
	ui.DynamicOn(func() shown {
		st := m.preview.State()
		if st.Err != nil && !st.Fetching {
			return shown{failure: st.Err.Error()}
		}
		rows := m.rows()
		if len(rows) == 0 {
			return shown{}
		}
		switch {
		case !slices.ContainsFunc(rows, func(r api.RepairReportDto) bool { return !logic.IsBlocked(r) }):
			return shown{title: "skillLayoutNeedsReviewTitle", hint: "skillLayoutNeedsReviewHint", count: len(rows)}
		case logic.MigrationSummary(rows).Migrating > 0:
			return shown{title: "skillLayoutOutdatedTitle", hint: "skillLayoutOutdatedHint", count: len(rows)}
		}
		return shown{title: "skillLayoutMissingLinksTitle", hint: "skillLayoutMissingLinksHint", count: len(rows)}
	}, func(now shown) {
		if now == (shown{}) {
			return
		}
		ui.Column().Style(s.Padding(kit.Space3, kit.Space3, 0, kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			// React says nothing when the preview fails, which reads as nothing to
			// migrate.
			if now.failure != "" {
				kit.Notice(kit.NoticeOptions{
					Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: now.failure,
					Trailing: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), m.preview.Refetch) },
				})
				return
			}
			title := t.T(now.title)                   //keys: skillLayoutNeedsReviewTitle skillLayoutOutdatedTitle skillLayoutMissingLinksTitle
			hint := t.T(now.hint, "count", now.count) //keys: skillLayoutNeedsReviewHint skillLayoutOutdatedHint skillLayoutMissingLinksHint
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusWarning, Title: title, Description: hint,
				Action: func() {
					kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("skillLayoutReview"), m.review)
				},
			})
		})
	})
	// The dialog stays when the banner goes: it holds the account of the run.
	m.dialog()
}

// review opens the dialog afresh.
func (m *migration) review() {
	m.result.Set(nil)
	m.picked.Set(nil)
	m.open.Set(true)
}

func (m *migration) apply() {
	names, count := m.scope()
	if m.pending.Peek() || count == 0 {
		return
	}
	e, t := m.d.e, m.d.e.T
	body := api.RepairRequest{Scope: "project", ProjectRoot: m.d.project.Path}
	m.pending.Set(true)
	m.result.Set(nil)
	go func() {
		res, err := e.API.RepairSkillsNamed(context.Background(), body, names)
		e.Post(func() {
			m.pending.Set(false)
			if err != nil {
				// Some may have moved before the one that failed.
				e.Queries.RepairFailed()
				e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("skillLayoutMigrateFailed", "message", err.Error())})
				return
			}
			m.result.Set(&res)
			e.Queries.SkillsWritten()
			if res.Refused {
				return
			}
			msg := logic.MigrationToastMessage(res.Skills)
			e.Toast(kit.ToastOptions{Status: kit.StatusSuccess, Title: t.T(msg.Key, //keys: skillLayoutMigratedAndTidied skillLayoutMigrated skillLayoutLinkedAndTidied skillLayoutSummaryLinkedDone skillLayoutSummaryTidiedDone skillLayoutNothingToMigrate
				"count", msg.Count, "links", msg.Links, "migrated", msg.Migrated, "linked", msg.Linked, "tidied", msg.Tidied)})
		})
	}()
}

// toggle ticks or unticks a skill.
func (m *migration) toggle(name string) {
	picked := m.picked.Peek()
	if picked == nil {
		picked = []string{}
		for _, r := range m.rows() {
			if !logic.IsBlocked(r) {
				picked = append(picked, r.Name)
			}
		}
	}
	if i := slices.Index(picked, name); i >= 0 {
		m.picked.Set(slices.Delete(slices.Clone(picked), i, i+1))
		return
	}
	m.picked.Set(append(slices.Clone(picked), name))
}

func (m *migration) isPicked(name string) bool {
	picked := m.picked.Get()
	return picked == nil || slices.Contains(picked, name)
}

func (m *migration) dialog() {
	t := m.d.e.T
	kit.WarnIconModal(m.open, kit.ModalOptions{Title: t.T("skillLayoutMigrateTitle"), Width: 512, Close: t.T("menu.close")}, "ArrowPath", func() {
		// Modal.Body's p-4, of which the dialog's body already keeps 3.
		ui.Column().Style(s.Padding(11, 13), s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Text(t.T("skillLayoutMigrateExplain"), kit.TextSm, kit.LineSm, kit.Muted)
			ui.Dynamic(m.body)
		})
	}, func() {
		kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { m.open.Set(false) }).Disabled(m.pending.Get)
		type confirm struct {
			label string
			count int
		}
		ui.DynamicOn(func() confirm {
			_, count := m.scope()
			label := "skillLayoutLinkN"
			switch {
			case m.result.Get() != nil:
				label = "skillLayoutRunAgain"
			case logic.MigrationSummary(m.rows()).Migrating > 0:
				label = "skillLayoutApplyN"
			}
			return confirm{label, count}
		}, func(now confirm) {
			label := t.T(now.label, "count", now.count) //keys: skillLayoutLinkN skillLayoutRunAgain skillLayoutApplyN
			kit.PendingButton(kit.Primary, 44, "", label, m.pending.Get, m.apply).
				Style(s.MinWidth(140)).Disabled(func() bool { return m.pending.Get() || now.count == 0 })
		})
	})
}

func (m *migration) body() {
	t := m.d.e.T
	shown, done := m.rows(), false
	if r := m.result.Get(); r != nil {
		shown, done = r.Skills, !r.DryRun
	} else if st := m.preview.State(); st.Err != nil && !st.Fetching {
		// React empties the list, which reads as nothing left to migrate.
		kit.Notice(kit.NoticeOptions{
			Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: st.Err.Error(),
			Trailing: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), m.preview.Refetch) },
		})
		return
	}
	counted := shown
	if !done {
		counted = slices.DeleteFunc(slices.Clone(shown), func(r api.RepairReportDto) bool {
			return !logic.IsBlocked(r) && !m.isPicked(r.Name)
		})
	}
	sum := logic.MigrationSummary(counted)
	pick := func(before, after string) string {
		if done {
			return after
		}
		return before
	}
	ui.Column().Style(
		s.Padding(kit.Space3), s.Gap(kit.Space1), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Default),
		s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
	).Children(func() {
		line := func(text string) { kit.Text(text, kit.TextXS, kit.LineXS, kit.Muted) }
		if sum.Migrating > 0 && sum.MasterParent != nil {
			key := pick("skillLayoutSummary", "skillLayoutSummaryDone")
			line(t.T(key, "count", sum.Migrating, "path", *sum.MasterParent, "links", sum.MigratingLinks)) //keys: skillLayoutSummary skillLayoutSummaryDone
		}
		if sum.Linking > 0 {
			key := pick("skillLayoutSummaryLinked", "skillLayoutSummaryLinkedDone")
			line(t.T(key, "count", sum.Linking, "links", sum.LinkingLinks)) //keys: skillLayoutSummaryLinked skillLayoutSummaryLinkedDone
		}
		if sum.Tidying > 0 {
			key := pick("skillLayoutSummaryTidied", "skillLayoutSummaryTidiedDone")
			line(t.T(key, "count", sum.Tidying)) //keys: skillLayoutSummaryTidied skillLayoutSummaryTidiedDone
		}
		if sum.Refused > 0 {
			kit.Text(t.T("skillLayoutSummaryBlocked", "count", sum.Refused), kit.TextXS, kit.LineXS, kit.Danger)
		}
		if len(sum.Fused) > 0 {
			line(t.T("skillLayoutStillShared", "agents", strings.Join(sum.Fused, ", ")))
		}
	})
	ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
		for _, row := range shown {
			m.row(row, done)
		}
	})
}

func (m *migration) row(row api.RepairReportDto, done bool) {
	t := m.d.e.T
	facts := logic.MigrationRowFacts(row)
	outcome := "skillRepairOutcome_" + row.Outcome
	if done {
		outcome = "skillRepairOutcome_done_" + row.Outcome
	}
	said := t.T(outcome) //keys: skillRepairOutcome_migrated skillRepairOutcome_reconciled skillRepairOutcome_relinked skillRepairOutcome_conformant skillRepairOutcome_tidied skillRepairOutcome_refused skillRepairOutcome_failed skillRepairOutcome_done_migrated skillRepairOutcome_done_reconciled skillRepairOutcome_done_relinked skillRepairOutcome_done_conformant skillRepairOutcome_done_tidied skillRepairOutcome_done_refused skillRepairOutcome_done_failed
	if facts.Refused {
		ui.Column().Style(
			s.Padding(kit.Space3), s.Gap(kit.Space2), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.30)),
			s.Align(s.Stretch),
		).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				kit.Line(row.Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium), s.Shrink(1))
				kit.Line(said, kit.TextXS, kit.LineXS, kit.Danger)
			})
			if row.Reason != nil {
				kit.Text(*row.Reason, kit.TextXS, kit.LineXS, kit.Danger)
			}
			if row.Fix != nil {
				// The command that unsticks the user, as it is, and to copy.
				ui.Text(*row.Fix).Selectable().Style(
					s.Padding(kit.Space2, kit.Space3), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary),
					s.Font("monospace"), s.BreakAll(true), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Foreground),
				)
			}
		})
		return
	}
	if facts.LinkCount > 0 {
		said += " · " + t.T("skillLayoutRowLinks", "count", facts.LinkCount)
	}
	if facts.UnlinkCount > 0 {
		key := "skillLayoutRowUnlinked"
		if done {
			key = "skillLayoutRowUnlinkedDone"
		}
		said += " · " + t.T(key, "count", facts.UnlinkCount) //keys: skillLayoutRowUnlinked skillLayoutRowUnlinkedDone
	}
	ui.Row().Style(s.Padding(kit.Space1, kit.Space1), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
		if !done {
			box := ui.NewSignal(m.isPicked(row.Name))
			kit.Checkbox(box, "", kit.CheckOptions{}).Label(row.Name).OnChange(func() { m.toggle(row.Name) })
		}
		kit.Line(row.Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		kit.Line(said, kit.TextXS, kit.LineXS, kit.Muted)
	})
}
