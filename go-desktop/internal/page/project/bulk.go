package project

// components/bulk-delete-dialog.tsx for servers and skills together.

import (
	"context"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// groups are what is checked and still there, servers before skills.
func (d *detail) groups() []logic.DeleteGroup {
	var out []logic.DeleteGroup
	source := func(from *api.ConfigSource) string {
		if from == nil {
			return ""
		}
		return string(*from)
	}
	agent := func(id *string) string {
		if id == nil {
			return ""
		}
		return *id
	}
	every := func(string) bool { return true }
	for _, g := range page.GroupMcps(d.mcps(), every) {
		if !d.mcpSel.Has(g.Key) {
			continue
		}
		group := logic.DeleteGroup{Key: g.Key, ResourceType: "mcp"}
		for _, m := range g.Items {
			group.Items = append(group.Items, logic.DeleteItem{Name: m.Name, Agent: agent(m.Agent), Source: source(m.Source)})
		}
		out = append(out, group)
	}
	for _, g := range page.GroupSkills(d.projectSkills(), every) {
		if !d.skillSel.Has(g.Name) {
			continue
		}
		group := logic.DeleteGroup{Key: g.Name, ResourceType: "skill"}
		for _, x := range g.Items {
			item := logic.DeleteItem{Name: x.Name, Agent: agent(x.Agent), Source: source(x.Source)}
			if x.SourcePath != nil {
				item.SourcePath = *x.SourcePath
			}
			group.Items = append(group.Items, item)
		}
		out = append(out, group)
	}
	return out
}

type holdersState struct {
	loading bool
	held    logic.Holders
	failure string
}

func (d *detail) bulkDelete() {
	e, t, open := d.e, d.e.T, d.bulkOpen
	include, pending := ui.NewSignal(false), ui.NewSignal(false)
	holders := ui.NewSignalFunc(holdersState{}, func(a, b holdersState) bool { return false })
	// Who holds each skill is asked at every opening.
	asked := 0
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			include.Set(false)
			return
		}
		asked++
		mine, groups := asked, d.groups()
		holders.Set(holdersState{loading: true})
		go func() {
			held, err := logic.FetchBulkHolders(context.Background(), e.API.SkillHolders, groups, "mixed", d.project.Path)
			e.Post(func() {
				if mine != asked {
					return
				}
				st := holdersState{held: held}
				if err != nil {
					st.failure = err.Error()
				}
				holders.Set(st)
			})
		}()
	})
	plan := func() logic.BulkDeletePlan {
		return logic.BuildBulkDeleteRequests(d.groups(), "mixed", holders.Get().held, include.Get(), d.project.Path)
	}
	unmanaged := func() []string {
		var out []string
		seen := map[string]bool{}
		for _, item := range logic.CollectUnmanagedDeleteTargets(d.groups(), holders.Get().held, "mixed") {
			if item.Agent != "" && !seen[item.Agent] {
				seen[item.Agent] = true
				out = append(out, e.Agents().Name(item.Agent))
			}
		}
		return out
	}
	blocked := func() bool {
		st := holders.Get()
		if st.loading || st.failure != "" {
			return true
		}
		e.Version()
		p := plan()
		return len(p.Requests)+len(p.SkillDeletes) == 0
	}

	remove := func() {
		if pending.Peek() || blocked() {
			return
		}
		groups, p, unmanagedToo := d.groups(), plan(), include.Peek()
		pending.Set(true)
		text := func(key string, values map[string]string) string {
			said := t.String(key)
			for name, value := range values {
				said = strings.ReplaceAll(said, "{{"+name+"}}", value)
			}
			return said
		}
		go func() {
			ctx := context.Background()
			errs := make([]error, len(p.Requests))
			var wg sync.WaitGroup
			for i, r := range p.Requests {
				wg.Go(func() { errs[i] = e.API.DeleteMcp(ctx, r.Name, r.Agent, r.Scope, r.ProjectRoot, r.Agents) })
			}
			var failures []logic.BulkFailedItem
			// One at a time: each holds the server's mutation lock.
			for _, del := range p.SkillDeletes {
				res, err := logic.DeleteSkill(ctx, e.API, logic.DeleteSkillOptions{
					Name: del.Name, Scopes: del.Scopes, Context: "bulk", Text: text,
					Intent:     logic.DeleteIntent{Kind: "from-agents", Agents: del.Agents, IncludeUnmanaged: unmanagedToo},
					Invalidate: func() { e.Post(e.Queries.SkillsWritten) },
				})
				switch {
				case err != nil:
					failures = append(failures, logic.BulkFailedItem{Name: del.Name, Error: err.Error()})
				case !res.Success:
					why := res.Message
					if why == "" {
						why = t.T("failedToDeleteSkill")
					}
					failures = append(failures, logic.BulkFailedItem{Name: del.Name, Error: why})
				}
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					r := p.Requests[i]
					failures = append(failures, logic.BulkFailedItem{Name: r.Name, Agent: r.Agent, Error: err.Error()})
				}
			}
			for _, key := range p.SkippedGroupKeys {
				failed := logic.BulkFailedItem{Name: key, Error: t.T("bulkDeleteKept")}
				for _, g := range groups {
					if g.Key == key && len(g.Items) > 0 {
						failed.Name, failed.Agent = g.Items[0].Name, g.Items[0].Agent
					}
				}
				failures = append(failures, failed)
			}
			e.Post(func() {
				pending.Set(false)
				e.Queries.McpsWritten()
				if len(failures) > 0 {
					count, items := logic.BulkFailureItemsLabel(failures)
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("bulkDeleteFailedItems", "count", count, "items", items)})
					return
				}
				open.Set(false)
				d.multi.Set(false)
				d.mcpSel.Set()
				d.skillSel.Set()
				d.choose("", "")
			})
		}()
	}

	kit.WarnModal(open, kit.ModalOptions{Title: t.T("bulkDeleteConfirmTitle"), Close: t.T("menu.close")}, func() {
		kit.DynamicOn(func() [2]string {
			st := holders.Get()
			if st.loading {
				return [2]string{"loading"}
			}
			return [2]string{"", st.failure}
		}, func(now [2]string) {
			switch {
			case now[0] != "":
				ui.Column().Style(s.PaddingY(32), s.Align(s.Center)).Children(func() { kit.Spinner(24) })
			case now[1] != "":
				ui.Column().Style(
					s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.DangerSoft), s.Align(s.Stretch),
				).Role(ui.RoleAlert).Label(now[1]).Children(func() {
					kit.Text(now[1], kit.TextSm, kit.LineSm, kit.Danger)
				})
			default:
				ui.Text(func() string {
					e.Version()
					return t.T("bulkDeleteMixedConfirm", "count", len(d.groups()))
				})
				ui.Dynamic(func() {
					e.Version()
					names := unmanaged()
					if len(names) == 0 {
						return
					}
					ui.Column().Style(
						s.MarginTop(kit.Space4), s.Padding(kit.Space3), s.Gap(kit.Space2), s.Radius(kit.RadiusSm),
						s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
					).Children(func() {
						kit.Text(t.T("bulkDeleteUnmanagedTitle"), kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
						kit.Text(t.T("bulkDeleteUnmanagedHint"), kit.TextXS, kit.LineXS, kit.Muted)
						for _, name := range names {
							kit.Text(name, kit.TextSm, kit.LineSm, kit.Foreground)
						}
						kit.Checkbox(include, t.T("deleteSkillIncludeUnmanaged"), kit.CheckOptions{}).Disabled(pending.Get)
					})
				})
			}
		})
	}, func() {
		kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
		kit.PendingButton(kit.Destructive, 44, "", t.T("deleteSelected"), pending.Get, remove).
			Style(s.MinWidth(120)).Disabled(blocked)
	})
}
