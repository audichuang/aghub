package skills

// components/manage-skill-agents-dialog.tsx.

import (
	"context"
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const dialogWidth = 512 // sm:max-w-lg

func coverageByAgent(rows []api.AgentSkillCoverageDto) logic.Coverage {
	c := logic.Coverage{}
	for _, r := range rows {
		c[r.ID] = r
	}
	return c
}

// installed are the agents that have a row of g.
func installed(g page.SkillGroup) []string {
	var ids []string
	for _, sk := range g.Items {
		if id := deref(sk.Agent); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// ManageAgents adds and removes the agents that have a skill. group is read
// again after every write, so the boxes follow what is installed by then.
func (d *Dialogs) ManageAgents(group func() (page.SkillGroup, bool), projectPath string) {
	e, t := d.e, d.e.T
	g, ok := group()
	if !ok {
		return
	}
	primary := g.Items[0]
	scope := sourceOf(primary)
	// desired holds the boxes the user touched; the others stay as installed.
	desired := ui.NewSignalFunc(map[string]bool{}, maps.Equal[map[string]bool, map[string]bool])
	states, applying, confirm := newStates(), ui.NewSignal(false), ui.NewSignal(false)

	has := func() []string {
		// The page redraws when its lists are read again.
		now, ok := group()
		if !ok {
			return nil
		}
		return installed(now)
	}
	// usable also lists a skill's agent that cannot be used now, or it could
	// not be removed; one switched off is not aghub's to manage.
	usable := func() []api.AgentInfo {
		on := has()
		var out []api.AgentInfo
		for _, a := range e.Agents().List {
			if logic.SupportsSkillMutation(a.AgentInfo, scope) && (a.IsUsable || !a.IsDisabled && slices.Contains(on, a.ID)) {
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
	diff := func() logic.SkillAgentDiff { return logic.ComputeSkillAgentDiff(ids(), has(), desired.Get()) }

	d.show(func(open *ui.Signal[bool]) {
		coverage := page.Use(e, query.SkillCoverage(e.API, scope, projectPath))
		ready := func() bool { st := coverage.State(); return st.HasData && st.Err == nil }
		// orphans says why the plan cannot run: nothing would be left to copy from.
		orphans := func(c logic.SkillAgentDiff) bool {
			if !logic.WouldOrphanSkill(has(), c.Added, c.Removed) {
				return false
			}
			d.toast(kit.StatusDanger, t.T("manageAgentsAddThenRemove"))
			return true
		}
		run := func() {
			confirm.Set(false)
			c := diff()
			// The plan may have changed while the confirmation showed.
			if !ready() || applying.Peek() || orphans(c) {
				return
			}
			yes := true
			req := api.ReconcileRequest{
				Source: api.ResourceLocatorDto{
					Agent: "claude", Scope: api.InstallScopeDto(scope), ProjectRoot: ptr(projectPath), Name: primary.Name,
				},
				Confirm: &yes,
			}
			if a := deref(primary.Agent); a != "" {
				req.Source.Agent = a
			}
			if len(c.Added) > 0 {
				req.Added = &c.Added
			}
			if len(c.Removed) > 0 {
				req.Removed = &c.Removed
			}
			touched := append(slices.Clone(c.Added), c.Removed...)
			applying.Set(true)
			states.Set(each(touched, agentState{pending: true}))
			go func() {
				res, err := e.API.ReconcileSkill(context.Background(), req)
				// A request that failed may have written part of its work.
				e.Queries.SkillsWritten()
				e.Post(func() {
					applying.Set(false)
					if err != nil {
						d.toast(kit.StatusDanger, err.Error())
						states.Set(each(touched, agentState{failed: true}))
						return
					}
					states.Set(results(res.Results))
					d.batch(res, "agentChangesApplied", open)
				})
			}()
		}
		apply := func() {
			c := diff()
			switch {
			case len(c.Added)+len(c.Removed) == 0 || orphans(c):
			case len(c.Removed) > 0:
				confirm.Set(true)
			default:
				run()
			}
		}
		kit.Modal(open, kit.ModalOptions{Title: t.T("manageAgents"), Width: dialogWidth, Close: t.T("menu.close")}, func() {
			ui.Column().Style(bodyInset, s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true), s.When(applying.Get, s.Opacity(.5))).Children(func() {
				// React leaves the boxes dead and says nothing when the coverage
				// cannot be read.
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
				type shown struct {
					agents []string
					ready  bool
				}
				ui.Dynamic(func() {
					d.agentList(agentList{
						agents: usable(), states: states, coverage: coverageByAgent(coverage.State().Data),
						name: t.T("selectAgentsForSkill"), empty: t.T("noTargetAgents"),
						selected: func() []string { return diff().Selected },
						change: func(next []string) {
							before, all := diff().Selected, ids()
							after := logic.ChangeSharedSelection(before, next, coverageByAgent(coverage.State().Data), all)
							// Only the boxes that flipped are remembered: a box
							// never touched must not turn into a removal.
							touched := maps.Clone(desired.Peek())
							for _, id := range all {
								if on := slices.Contains(after, id); on != slices.Contains(before, id) {
									touched[id] = on
								}
							}
							desired.Set(touched)
						},
						diff:     func(id string) string { return diff().Labels[id] },
						disabled: func() bool { return applying.Get() || !ready() },
					})
				})
			})
		}, func() {
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(applying.Get)
			kit.DynamicOn(applying.Get, func(busy bool) {
				label := t.T("applyChanges")
				if busy {
					label = t.T("applying")
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", label, apply).Disabled(func() bool {
					c := diff()
					return applying.Get() || !ready() || len(c.Added)+len(c.Removed) == 0
				})
			})
		})
		kit.DynamicOn(confirm.Get, func(asking bool) {
			if !asking {
				return
			}
			kit.AlertDialog(confirm, kit.AlertOptions{
				Title: t.T("bulkAgentsConfirmRemoveTitle"), Body: t.T("manageAgentsConfirmRemoveBody", "count", len(diff().Removed)),
				Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("applyChanges"), Close: t.T("menu.close"), OnConfirm: run,
			})
		})
	})
}

// batch says how a transfer or a reconcile went, and closes on a full success.
func (d *Dialogs) batch(res api.OperationBatchResponse, applied string, open *ui.Signal[bool]) {
	t := d.e.T
	if res.FailedCount == 0 {
		d.toast(kit.StatusSuccess, t.T(applied, "count", res.SuccessCount)) //keys: agentChangesApplied transferApplied
		open.Set(false)
		return
	}
	d.toast(kit.StatusDanger, t.T("agentChangesFailed", "success", res.SuccessCount, "failed", res.FailedCount))
}
