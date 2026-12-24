package skills

// components/skill-detail-dialogs.tsx: delete a skill, or one of its places.

import (
	"context"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func deleteItems(items []api.SkillResponse) []logic.DeleteItem {
	out := make([]logic.DeleteItem, len(items))
	for i, sk := range items {
		out[i] = logic.DeleteItem{Name: sk.Name, Agent: deref(sk.Agent), SourcePath: deref(sk.SourcePath)}
		if sk.Source != nil {
			out[i].Source = string(*sk.Source)
		}
	}
	return out
}

// Delete asks to remove the skill of g from every agent aghub manages it for.
func (d *Dialogs) Delete(g page.SkillGroup, projectPath string) {
	e, t := d.e, d.e.T
	name := g.Items[0].Name
	items := deleteItems(g.Items)
	pending, include := ui.NewSignal(false), ui.NewSignal(false)
	key := query.Key{"skill-holders", name, projectPath}
	for _, item := range items {
		key = append(key, item.Source, item.Agent)
	}
	d.show(func(open *ui.Signal[bool]) {
		holders := page.Use(e, query.Holders(key, func(ctx context.Context) (logic.Holders, error) {
			return logic.FetchHoldersForSkill(ctx, e.API.SkillHolders, name, items, projectPath)
		}))
		// targets is empty until the server said who manages what.
		targets := func() logic.DeleteTargets {
			st := holders.State()
			if !st.HasData || st.Err != nil || st.Fetching {
				return logic.DeleteTargets{}
			}
			return logic.SplitDeleteTargets(items, st.Data, include.Get())
		}
		run := func() {
			named := targets().Named
			if pending.Peek() || len(named) == 0 {
				return
			}
			var agents []string
			for _, item := range named {
				agents = append(agents, item.Agent)
			}
			intent := logic.DeleteIntent{Kind: "from-agents", Agents: agents, IncludeUnmanaged: include.Peek()}
			pending.Set(true)
			go func() {
				res, err := logic.DeleteSkill(context.Background(), e.API, logic.DeleteSkillOptions{
					Name: name, Scopes: logic.ScopeTargetsFor(named, projectPath), Intent: intent,
					Context: "single", Text: d.text, Invalidate: e.Queries.SkillsWritten,
				})
				e.Post(func() {
					pending.Set(false)
					if d.refused(res, err) {
						return
					}
					if res.UnmanagedKept {
						d.toast(kit.StatusAccent, t.T("deleteSkillKeptForUnmanaged"))
					}
					open.Set(false)
				})
			}()
		}
		kit.IconModal(open, kit.ModalOptions{Title: t.T("deleteSkill"), Close: t.T("menu.close")}, "ExclamationTriangle", kit.Warning, func() {
			type shown struct {
				fetching bool
				why      string
				include  bool
			}
			ui.Column().Style(s.Padding(kit.Space2, 5), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(func() shown {
					st := holders.State()
					v := shown{fetching: st.Fetching, include: include.Get()}
					if st.Err != nil {
						v.why = st.Err.Error()
					}
					return v
				}, func(v shown) {
					switch {
					case v.fetching:
						ui.Row().Style(s.Padding(kit.Space6+kit.Space2, 0), s.Justify(s.Center)).Children(func() { kit.Spinner(24) })
					case v.why != "":
						d.readFailed(holders.State().Err, func() { holders.Refetch() })
					default:
						d.deleteTargets(targets(), include, pending.Get)
					}
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
			kit.PendingLabelButton(kit.Destructive, kit.ButtonMd, t.T("deleteAll"), t.T("deleting"), pending.Get, run).
				Disabled(func() bool { return len(targets().Named) == 0 })
		})
	})
}

// refused tells of a delete that did not take away what was asked.
func (d *Dialogs) refused(res logic.DeleteResult, err error) bool {
	switch {
	case err != nil:
		d.toast(kit.StatusDanger, err.Error())
	case !res.Success:
		why := res.Message
		if why == "" {
			why = d.e.T.T("failedToDeleteSkill")
		}
		d.toast(kit.StatusDanger, why)
	default:
		return false
	}
	return true
}

func (d *Dialogs) deleteTargets(tg logic.DeleteTargets, include *ui.Signal[bool], pending func() bool) {
	t := d.e.T
	agents := d.e.Agents()
	named := func(id string) string {
		if id == "" {
			return t.T("default")
		}
		return agents.Name(id)
	}
	row := func(item logic.DeleteItem, mark bool) {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			if mark {
				kit.Icon("XCircle", 16, kit.Danger)
			}
			kit.Line(named(item.Agent), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.NoShrink(true))
			if item.SourcePath != "" {
				kit.Line(item.SourcePath, kit.TextXS, kit.LineXS, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0))).Tooltip(item.SourcePath)
			}
		})
	}
	heading := func(text string) {
		kit.Line(strings.ToUpper(text), kit.TextXS, kit.LineXS, kit.Muted).Role(ui.RoleHeading).Level(4).
			Style(s.FontWeight(s.Medium), s.LetterSpacing(.3))
	}
	kit.Text(t.T("deleteSkillWarning", "count", len(tg.Named)), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space4))
	ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
		for _, section := range []struct{ scope, title string }{
			{"global", t.T("globalSkills")}, {"project", t.T("projectSkills")},
		} {
			var rows []logic.DeleteItem
			for _, item := range tg.Managed {
				if item.Source == section.scope {
					rows = append(rows, item)
				}
			}
			if len(rows) == 0 {
				continue
			}
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
				heading(section.title)
				for _, item := range rows {
					row(item, true)
				}
			})
		}
	})
	if len(tg.Unmanaged) == 0 {
		return
	}
	ui.Column().Style(
		s.MarginTop(kit.Space4), s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
	).Children(func() {
		heading(t.T("deleteSkillUnmanagedTitle"))
		kit.Text(t.T("deleteSkillUnmanagedHint"), kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space1), s.MarginBottom(kit.Space2))
		ui.Column().Style(s.Gap(kit.Space1), s.MarginBottom(kit.Space3), s.Align(s.Stretch)).Children(func() {
			for _, item := range tg.Unmanaged {
				row(item, false)
			}
		})
		kit.Checkbox(include, t.T("deleteSkillIncludeUnmanaged"), kit.CheckOptions{}).Disabled(pending)
	})
}

// DeleteLocation asks to remove the one copy of name that l is.
func (d *Dialogs) DeleteLocation(name string, l logic.LocationGroup, projectPath string) {
	e, t := d.e, d.e.T
	if len(l.Installations) == 0 {
		return
	}
	pending := ui.NewSignal(false)
	scope := "global"
	if l.Installations[0].Source == "project" {
		scope = "project"
	}
	var ids, names []string
	for _, x := range l.Installations {
		ids = append(ids, x.Agent)
		names = append(names, e.Agents().Name(x.Agent))
	}
	d.show(func(open *ui.Signal[bool]) {
		run := func() {
			intent := logic.DeleteIntent{Kind: "by-path", SourcePath: l.SourcePath, Scope: scope, Agents: ids}
			if scope == "project" {
				intent.ProjectRoot = ptr(projectPath)
			}
			pending.Set(true)
			go func() {
				res, err := logic.DeleteSkill(context.Background(), e.API, logic.DeleteSkillOptions{
					Name: name, Intent: intent, Context: "single", Text: d.text, Invalidate: e.Queries.SkillsWritten,
				})
				e.Post(func() {
					pending.Set(false)
					if !d.refused(res, err) {
						open.Set(false)
					}
				})
			}()
		}
		agents := strings.Join(names, ", ")
		title := t.T("deleteSkillForAgentTitle", "agent", agents)
		warning := t.T("deleteSkillForAgentWarning", "name", name, "agent", agents)
		place := t.T(scope) //keys: global project
		if len(ids) > 1 {
			title = t.T("deleteSkillTitle")
			warning = t.T("deleteSkillForAgentsWarning", "name", name, "agents", agents)
			place = t.T("sharedLocation")
		}
		kit.AlertContent(open, kit.AlertOptions{
			Title: title, Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("delete"), Close: t.T("menu.close"),
			OnConfirm: run, Pending: pending.Get,
		}, t.T("deleting"), func() {
			ui.Text(warning)
			ui.Column().Style(
				s.MarginTop(kit.Space4), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.RadiusSm),
				s.Background(kit.SurfaceSecondary), s.Align(s.Stretch), s.NoShrink(true),
			).Children(func() {
				kit.Text(place, 11, 16.5, kit.Muted)
				kit.Text(path.Dir(l.SourcePath), kit.TextXS, kit.LineXS, kit.Foreground).Style(s.Font("monospace"), s.MarginTop(kit.Space1))
			})
		})
	})
}
