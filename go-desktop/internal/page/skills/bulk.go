package skills

// components/bulk-delete-dialog.tsx and bulk-manage-group-agents-dialog.tsx,
// for skills.

import (
	"context"
	"errors"
	"fmt"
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

// BulkDelete asks to remove every skill of groups; done runs once all went.
func (d *Dialogs) BulkDelete(groups []page.SkillGroup, projectPath string, done func()) {
	e, t := d.e, d.e.T
	targets := make([]logic.DeleteGroup, len(groups))
	key := query.Key{"bulk-holders", projectPath}
	for i, g := range groups {
		targets[i] = logic.DeleteGroup{Key: g.Name, Items: deleteItems(g.Items)}
		key = append(key, g.Name)
		for _, item := range targets[i].Items {
			key = append(key, item.Source, item.Agent)
		}
	}
	pending, include := ui.NewSignal(false), ui.NewSignal(false)

	d.show(func(open *ui.Signal[bool]) {
		holders := page.Use(e, query.Holders(key, func(ctx context.Context) (logic.Holders, error) {
			return logic.FetchBulkHolders(ctx, e.API.SkillHolders, targets, "skill", projectPath)
		}))
		// plan is empty until the server said who manages what.
		plan := func() logic.BulkDeletePlan {
			st := holders.State()
			if !st.HasData || st.Err != nil || st.Fetching {
				return logic.BulkDeletePlan{}
			}
			return logic.BuildBulkDeleteRequests(targets, "skill", st.Data, include.Get(), projectPath)
		}
		run := func() {
			p, unmanaged := plan(), include.Peek()
			if pending.Peek() || len(p.SkillDeletes) == 0 {
				return
			}
			pending.Set(true)
			go func() {
				var failures []logic.BulkFailedItem
				// One at a time: every delete takes the server's mutation lock.
				for _, del := range p.SkillDeletes {
					res, err := logic.DeleteSkill(context.Background(), e.API, logic.DeleteSkillOptions{
						Name: del.Name, Scopes: del.Scopes, Context: "bulk", Text: d.text, Invalidate: e.Queries.SkillsWritten,
						Intent: logic.DeleteIntent{Kind: "from-agents", Agents: del.Agents, IncludeUnmanaged: unmanaged},
					})
					if err == nil && !res.Success {
						why := res.Message
						if why == "" {
							why = t.T("failedToDeleteSkill")
						}
						err = errors.New(why)
					}
					if err != nil {
						failures = append(failures, logic.BulkFailedItem{Name: del.Name, Error: err.Error()})
					}
				}
				for _, name := range p.SkippedGroupKeys {
					failures = append(failures, logic.BulkFailedItem{Name: name, Error: t.T("bulkDeleteKept")})
				}
				e.Post(func() {
					pending.Set(false)
					if len(failures) > 0 {
						count, items := logic.BulkFailureItemsLabel(failures)
						d.toast(kit.StatusDanger, t.T("bulkDeleteFailedItems", "count", count, "items", items))
						return
					}
					done()
					open.Set(false)
				})
			}()
		}
		kit.WarnModal(open, kit.ModalOptions{Title: t.T("bulkDeleteConfirmTitle"), Close: t.T("menu.close")}, func() {
			// No padding of its own, unlike the page's other dialogs.
			ui.Column().Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				type shown struct {
					fetching bool
					why      string
				}
				kit.DynamicOn(func() shown {
					st := holders.State()
					v := shown{fetching: st.Fetching}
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
						kit.Text(t.T("bulkDeleteSkillConfirm", "count", len(targets)), kit.TextSm, kit.LineSm, kit.Muted)
						d.bulkUnmanaged(targets, holders.State().Data, include, pending.Get)
					}
				})
			})
		}, func() {
			kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
			kit.PendingButton(kit.Destructive, 44, "", t.T("deleteSelected"), pending.Get, run).Style(s.MinWidth(120)).
				Disabled(func() bool { return pending.Get() || len(plan().SkillDeletes) == 0 })
		})
	})
}

func (d *Dialogs) bulkUnmanaged(targets []logic.DeleteGroup, holders logic.Holders, include *ui.Signal[bool], pending func() bool) {
	t := d.e.T
	var agents []string
	for _, item := range logic.CollectUnmanagedDeleteTargets(targets, holders, "skill") {
		if item.Agent != "" && !slices.Contains(agents, item.Agent) {
			agents = append(agents, item.Agent)
		}
	}
	if len(agents) == 0 {
		return
	}
	names := d.e.Agents()
	ui.Column().Style(
		s.MarginTop(kit.Space4), s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
	).Children(func() {
		kit.Line(strings.ToUpper(t.T("bulkDeleteUnmanagedTitle")), kit.TextXS, kit.LineXS, kit.Muted).Role(ui.RoleHeading).Level(4).
			Style(s.FontWeight(s.Medium), s.LetterSpacing(.3), s.MarginBottom(kit.Space1))
		kit.Text(t.T("bulkDeleteUnmanagedHint"), kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginBottom(kit.Space2))
		ui.Column().Style(s.Gap(kit.Space1), s.MarginBottom(kit.Space3), s.Align(s.Stretch)).Children(func() {
			for _, id := range agents {
				kit.Line(names.Name(id), kit.TextSm, kit.LineSm, kit.Foreground)
			}
		})
		kit.Checkbox(include, t.T("deleteSkillIncludeUnmanaged"), kit.CheckOptions{}).Disabled(pending)
	})
}

// BulkManage sets which agents have the skills of source.
func (d *Dialogs) BulkManage(source string, groups []page.SkillGroup, scope, projectPath string) {
	e, t := d.e, d.e.T
	resources := make([]logic.InstalledSkill, len(groups))
	var holding []string
	for i, g := range groups {
		resources[i] = logic.InstalledSkill{Name: g.Name}
		for _, sk := range g.Items {
			if a := deref(sk.Agent); a != "" {
				resources[i].Items = append(resources[i].Items, logic.Install{Agent: a, Source: sourceOf(sk)})
				holding = append(holding, a)
			}
		}
	}
	applying, confirm, done := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(0)
	// An unavailable holder stays listed so it can be removed; a disabled one
	// is not aghub's to manage.
	usable := func() []api.AgentInfo {
		var out []api.AgentInfo
		for _, a := range e.Agents().List {
			if logic.SupportsSkillMutation(a.AgentInfo, scope) && (a.IsUsable || !a.IsDisabled && slices.Contains(holding, a.ID)) {
				out = append(out, a.AgentInfo)
			}
		}
		return out
	}
	ids := func() []string {
		var out []string
		for _, a := range usable() {
			out = append(out, a.ID)
		}
		return out
	}
	// boxes are made as agents show; a box the user left alone is not a change.
	boxes, initial := map[string]*ui.Signal[ui.CheckState]{}, map[string]ui.CheckState{}
	stats := map[string]logic.GroupAgentStat{}
	touched := ui.NewSignal(0)
	box := func(id string) *ui.Signal[ui.CheckState] {
		if b := boxes[id]; b != nil {
			return b
		}
		stat := logic.ComputeGroupAgentStats(resources, []string{id})[0]
		state := map[string]ui.CheckState{"all": ui.CheckOn, "some": ui.CheckMixed, "none": ui.CheckOff}[stat.State]
		stats[id], initial[id], boxes[id] = stat, state, ui.NewSignal(state)
		return boxes[id]
	}
	plans := func() []logic.SkillReconcilePlan {
		touched.Get()
		var changed, desired []string
		for _, id := range ids() {
			if now := box(id).Get(); now != initial[id] {
				changed = append(changed, id)
				if now == ui.CheckOn {
					desired = append(desired, id)
				}
			}
		}
		return logic.BuildReconcilePlans(resources, changed, desired)
	}
	removals := func() (n int) {
		for _, p := range plans() {
			if len(p.Removed) > 0 {
				n++
			}
		}
		return n
	}

	d.show(func(open *ui.Signal[bool]) {
		coverage := page.Use(e, query.SkillCoverage(e.API, scope, projectPath))
		ready := func() bool { st := coverage.State(); return st.HasData && st.Err == nil }
		apply := func() {
			confirm.Set(false)
			all := plans()
			if !ready() || applying.Peek() || len(all) == 0 {
				return
			}
			done.Set(0)
			applying.Set(true)
			go func() {
				success, failed, first := 0, 0, ""
				for i, p := range all {
					yes := true
					req := api.ReconcileRequest{
						Source: api.ResourceLocatorDto{
							Agent: p.SourceAgent, Scope: api.InstallScopeDto(p.Scope), ProjectRoot: ptr(projectPath), Name: p.Name,
						},
						Confirm: &yes,
					}
					if len(p.Added) > 0 {
						req.Added = &p.Added
					}
					if len(p.Removed) > 0 {
						req.Removed = &p.Removed
					}
					res, err := e.API.ReconcileSkill(context.Background(), req)
					switch {
					case err != nil:
						failed++
						// The first reason is the only part the user can act on.
						if first == "" {
							first = err.Error()
						}
					case res.FailedCount > 0:
						failed++
						if i := slices.IndexFunc(res.Results, func(r api.OperationResultDto) bool { return r.Error != nil }); i >= 0 && first == "" {
							first = deref(res.Results[i].Error)
						}
					default:
						success++
					}
					e.Post(func() { done.Set(i + 1) })
				}
				e.Queries.SkillsWritten()
				e.Post(func() {
					applying.Set(false)
					if failed == 0 {
						d.toast(kit.StatusSuccess, t.T("bulkAgentsDone", "count", success))
					} else {
						e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("bulkAgentsSomeFailed", "success", success, "failed", failed), Description: first})
					}
					open.Set(false)
				})
			}()
		}
		press := func() {
			switch {
			case len(plans()) == 0:
			case removals() > 0:
				confirm.Set(true)
			default:
				apply()
			}
		}
		kit.Modal(open, kit.ModalOptions{Title: t.T("bulkManageGroupAgents"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			ui.Column().Style(bodyInset, s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Text(t.T("bulkManageGroupAgentsHint", "source", source, "count", len(resources)), kit.TextSm, kit.LineSm, kit.Muted).
					Style(s.MarginBottom(kit.Space3))
				kit.DynamicOn(func() string {
					if err := coverage.State().Err; err != nil {
						return err.Error()
					}
					return ""
				}, func(why string) {
					if why != "" {
						d.loadFailed(coverage.State().Err, func() { coverage.Refetch() })
					}
				})
				kit.DynamicOn(func() string { return strings.Join(ids(), " ") }, func(string) {
					agents := usable()
					if len(agents) == 0 {
						kit.Text(t.T("noTargetAgents"), kit.TextSm, kit.LineSm, kit.Muted)
						return
					}
					ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch), s.When(applying.Get, s.Opacity(.5))).Children(func() {
						for _, a := range agents {
							state := box(a.ID)
							ui.Row().Style(s.PaddingX(kit.Space2), s.PaddingY(kit.Space1_5), s.Gap(kit.Space3), s.Align(s.Center), s.Radius(kit.RadiusSm), s.Hover(s.Background(kit.SurfaceSecondary))).Children(func() {
								ui.Column().Style(s.Grow(1), s.Align(s.Start)).Children(func() {
									kit.CheckboxMixed(state, a.DisplayName, kit.CheckOptions{Secondary: true}).
										Disabled(func() bool { return applying.Get() || !ready() }).
										OnChange(func() {
											// An agent that shares a slot goes with it.
											next := state.Peek()
											for _, id := range logic.ExpandSelection([]string{a.ID}, coverageByAgent(coverage.State().Data), ids()) {
												box(id).Set(next)
											}
											touched.Set(touched.Peek() + 1)
										})
									ui.Show(func() bool { return len(coverageByAgent(coverage.State().Data)[a.ID].SharedWith) > 0 }, func() {
										kit.Text(t.T("sourceSharedAgentGroup"), kit.TextXS, kit.LineXS, kit.Muted).Style(s.PaddingLeft(kit.Space6 + kit.Space1))
									})
								})
								kit.Text(fmt.Sprintf("%d/%d", stats[a.ID].Installed, stats[a.ID].Total), kit.TextXS, kit.LineXS, kit.Muted)
							})
						}
					})
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(applying.Get)
			kit.DynamicOn(func() [2]int {
				if !applying.Get() {
					return [2]int{}
				}
				return [2]int{1, done.Get()}
			}, func(now [2]int) {
				label := t.T("bulkAgentsApply")
				if now[0] == 1 {
					label = t.T("bulkAgentsApplying", "done", now[1], "total", len(plans()))
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", label, press).
					Disabled(func() bool { return applying.Get() || !ready() || len(plans()) == 0 })
			})
		})
		kit.DynamicOn(confirm.Get, func(asking bool) {
			if !asking {
				return
			}
			kit.AlertDialog(confirm, kit.AlertOptions{
				Title: t.T("bulkAgentsConfirmRemoveTitle"), Body: t.T("bulkAgentsConfirmRemoveBody", "count", removals()),
				Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("bulkAgentsApply"), Close: t.T("menu.close"), OnConfirm: apply,
			})
		})
	})
}
