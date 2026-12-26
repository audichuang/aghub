package mcp

// components/bulk-delete-dialog.tsx and bulk-manage-group-agents-dialog.tsx,
// for servers.

import (
	"context"
	"fmt"
	"slices"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

type bulk struct {
	manage, remove func()
	dialogs        func()
}

// selected are the checked groups that are still there.
func (v *view) selected() []page.McpGroup {
	return slices.DeleteFunc(v.groups(), func(g page.McpGroup) bool { return !v.sel.Has(g.Key) })
}

func (v *view) newBulk() bulk {
	removeOpen, removeDialog := v.bulkDelete()
	manageOpen, manageDialog := v.bulkAgents()
	return bulk{manage: manageOpen, remove: removeOpen, dialogs: func() {
		removeDialog()
		manageDialog()
	}}
}

func (v *view) bulkDelete() (show, dialog func()) {
	t := v.e.T
	open, pending := ui.NewSignal(false), ui.NewSignal(false)
	remove := func() {
		var groups []logic.DeleteGroup
		names := map[string]string{}
		for _, g := range v.selected() {
			group := logic.DeleteGroup{Key: g.Key}
			for _, m := range g.Items {
				item := logic.DeleteItem{Name: m.Name, Agent: deref(m.Agent)}
				if m.Source != nil {
					item.Source = string(*m.Source)
				}
				group.Items = append(group.Items, item)
			}
			names[g.Key] = g.Items[0].Name
			groups = append(groups, group)
		}
		if len(groups) == 0 || pending.Peek() {
			return
		}
		plan := logic.BuildBulkDeleteRequests(groups, "mcp", logic.Holders{}, false, "")
		errs := make([]error, len(plan.Requests))
		pending.Set(true)
		v.run(func(ctx context.Context) {
			var wg sync.WaitGroup
			for i, r := range plan.Requests {
				wg.Go(func() { errs[i] = v.e.API.DeleteMcp(ctx, r.Name, r.Agent, r.Scope, r.ProjectRoot, r.Agents) })
			}
			wg.Wait()
		}, func() {
			pending.Set(false)
			var failures []logic.BulkFailedItem
			for i, err := range errs {
				if err != nil {
					r := plan.Requests[i]
					failures = append(failures, logic.BulkFailedItem{Name: r.Name, Agent: r.Agent, Error: reason(err)})
				}
			}
			for _, key := range plan.SkippedGroupKeys {
				failures = append(failures, logic.BulkFailedItem{Name: names[key], Error: t.T("bulkDeleteKept")})
			}
			if len(failures) > 0 {
				count, items := logic.BulkFailureItemsLabel(failures)
				v.toast(kit.StatusDanger, t.T("bulkDeleteFailedItems", "count", count, "items", items), "")
				return
			}
			open.Set(false)
			v.sel.Set()
			v.multi.Set(false)
		})
	}
	dialog = func() {
		kit.WarnModal(open, kit.ModalOptions{Title: t.T("bulkDeleteConfirmTitle"), Close: t.T("menu.close")}, func() {
			ui.Text(func() string {
				v.e.Version()
				return t.T("bulkDeleteMcpConfirm", "count", len(v.selected()))
			})
		}, func() {
			kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
			kit.PendingButton(kit.Destructive, 44, "", t.T("deleteSelected"), pending.Get, remove).Style(s.MinWidth(120))
		})
	}
	return func() { open.Set(true) }, dialog
}

func (v *view) bulkAgents() (show, dialog func()) {
	t := v.e.T
	open, applying, confirm := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	done := ui.NewSignal(0)
	var resources []logic.InstalledSkill
	var agents []api.AgentInfo
	var checks, initial = map[string]*ui.Signal[ui.CheckState]{}, map[string]ui.CheckState{}
	stats := map[string]logic.GroupAgentStat{}

	// plans make each server's agents match the boxes the user changed; the
	// others are left as they are.
	plans := func() []logic.SkillReconcilePlan {
		var touched, desired []string
		for _, a := range agents {
			if now := checks[a.ID].Get(); now != initial[a.ID] {
				touched = append(touched, a.ID)
				if now == ui.CheckOn {
					desired = append(desired, a.ID)
				}
			}
		}
		return logic.BuildReconcilePlans(resources, touched, desired)
	}
	removals := func(all []logic.SkillReconcilePlan) (n int) {
		for _, p := range all {
			if len(p.Removed) > 0 {
				n++
			}
		}
		return n
	}
	apply := func() {
		confirm.Set(false)
		all := plans()
		done.Set(0)
		applying.Set(true)
		success, failed, first := 0, 0, ""
		v.run(func(ctx context.Context) {
			for i, p := range all {
				res, err := v.e.API.ReconcileMcp(ctx, reconcileRequest(p.SourceAgent, p.Scope, p.Name, p.Added, p.Removed))
				why := ""
				switch {
				case err != nil:
					why = reason(err)
				case res.FailedCount > 0:
					if e := firstError(res.Results); e != nil {
						why = e.Error()
					}
				}
				if err == nil && res.FailedCount == 0 {
					success++
				} else {
					failed++
				}
				if first == "" {
					first = why
				}
				v.e.Post(func() { done.Set(i + 1) })
			}
		}, func() {
			applying.Set(false)
			if failed == 0 {
				v.toast(kit.StatusSuccess, t.T("bulkMcpAgentsDone", "count", success), "")
			} else {
				v.toast(kit.StatusDanger, t.T("bulkAgentsSomeFailed", "success", success, "failed", failed), first)
			}
			open.Set(false)
		})
	}
	press := func() {
		all := plans()
		switch {
		case applying.Peek() || len(all) == 0:
		case removals(all) > 0:
			confirm.Set(true)
		default:
			apply()
		}
	}
	show = func() {
		resources = nil
		for _, g := range v.selected() {
			r := logic.InstalledSkill{Name: g.Items[0].Name}
			for _, m := range g.Items {
				if deref(m.Agent) != "" {
					r.Items = append(r.Items, logic.Install{Agent: *m.Agent, Source: sourceScope(m.Source)})
				}
			}
			resources = append(resources, r)
		}
		agents = v.capableIn("global", nil)
		ids := make([]string, len(agents))
		for i, a := range agents {
			ids[i] = a.ID
		}
		for _, stat := range logic.ComputeGroupAgentStats(resources, ids) {
			state := map[string]ui.CheckState{"all": ui.CheckOn, "some": ui.CheckMixed, "none": ui.CheckOff}[stat.State]
			stats[stat.AgentID], initial[stat.AgentID] = stat, state
			checks[stat.AgentID] = ui.NewSignal(state)
		}
		open.Set(true)
	}
	dialog = func() {
		kit.Modal(open, kit.ModalOptions{Title: t.T("bulkManageMcpAgents"), Close: t.T("menu.close"), Width: dialogWidth}, func() {
			padded(kit.Space3, func() {
				ui.Text(t.T("bulkManageMcpAgentsHint", "count", len(resources)))
				if len(agents) == 0 {
					ui.Text(t.T("noTargetAgents"))
					return
				}
				ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
					for _, a := range agents {
						ui.Row().Style(s.PaddingX(kit.Space2), s.PaddingY(kit.Space1_5), s.Gap(kit.Space3), s.Align(s.Center), s.Radius(kit.RadiusSm)).Children(func() {
							box := kit.CheckboxMixed(checks[a.ID], a.DisplayName, kit.CheckOptions{Secondary: true})
							box.Style(s.Grow(1)).Disabled(applying.Get)
							kit.Text(fmt.Sprintf("%d/%d", stats[a.ID].Installed, stats[a.ID].Total), kit.TextXS, kit.LineXS, kit.Muted)
						})
					}
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(applying.Get)
			kit.DynamicOn(func() [2]int {
				if !applying.Get() {
					return [2]int{-1, 0}
				}
				return [2]int{done.Get(), 0}
			}, func(now [2]int) {
				label := t.T("bulkAgentsApply")
				if now[0] >= 0 {
					label = t.T("bulkAgentsApplying", "done", now[0], "total", len(plans()))
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", label, press).Disabled(func() bool { return applying.Get() || len(plans()) == 0 })
			})
		})
		kit.DynamicOn(confirm.Get, func(on bool) {
			if !on {
				return
			}
			kit.AlertDialog(confirm, kit.AlertOptions{
				Title: t.T("bulkAgentsConfirmRemoveTitle"), Body: t.T("bulkMcpAgentsConfirmRemoveBody", "count", removals(plans())),
				Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("bulkAgentsApply"), Close: t.T("menu.close"),
				OnConfirm: apply,
			})
		})
	}
	return show, dialog
}
