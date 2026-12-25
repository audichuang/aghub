package skills

// The dialog of components/withheld-skills-row.tsx.

import (
	"context"
	"errors"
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

type withheldItem struct {
	boxes         map[string]*ui.Signal[bool]
	confirm, busy *ui.Signal[string] // busy is "grant", "delete" or ""
}

// Withheld offers the skills of scope that no agent reads their two ways out.
func (d *Dialogs) Withheld(scope, projectPath string) {
	e, t := d.e, d.e.T
	usable := func() []api.AgentInfo {
		var out []api.AgentInfo
		for _, a := range e.Agents().List {
			if a.IsUsable && logic.SupportsSkillMutation(a.AgentInfo, scope) {
				out = append(out, a.AgentInfo)
			}
		}
		return out
	}
	items := map[string]*withheldItem{}
	item := func(name string) *withheldItem {
		if items[name] == nil {
			items[name] = &withheldItem{map[string]*ui.Signal[bool]{}, ui.NewSignal(""), ui.NewSignal("")}
		}
		return items[name]
	}
	box := func(it *withheldItem, agent string) *ui.Signal[bool] {
		if it.boxes[agent] == nil {
			it.boxes[agent] = ui.NewSignal(false)
		}
		return it.boxes[agent]
	}
	picked := func(it *withheldItem) (out []string) {
		for _, a := range usable() {
			if box(it, a.ID).Get() {
				out = append(out, a.ID)
			}
		}
		return out
	}

	grant := func(name, path string) {
		it := item(name)
		agents := picked(it)
		if path == "" || len(agents) == 0 || it.busy.Peek() != "" {
			return
		}
		it.busy.Set("grant")
		go func() {
			var failed []string
			// One agent per request: the route reuses the Master and leaves its
			// lock entry alone.
			for _, id := range agents {
				if _, err := e.API.ImportSkill(context.Background(), id, api.ImportSkillRequest{Path: path}, projectPath); err != nil {
					failed = append(failed, id+": "+err.Error())
				}
			}
			e.Queries.SkillsWritten()
			e.Post(func() {
				it.busy.Set("")
				if len(failed) > 0 {
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("withheldSkillsGrantFailed", "name", name), Description: strings.Join(failed, "\n"), Persist: true})
					return
				}
				d.toast(kit.StatusSuccess, t.T("withheldSkillsGranted", "name", name, "count", len(agents)))
			})
		}()
	}
	remove := func(name string) {
		it, agents := item(name), ui.Untrack(usable)
		if len(agents) == 0 || it.busy.Peek() != "" {
			return
		}
		agent := agents[0].ID
		it.busy.Set("delete")
		go func() {
			res, err := logic.DeleteSkill(context.Background(), e.API, logic.DeleteSkillOptions{
				Name: name, Scope: scope, ProjectRoot: projectPath, Agent: agent, Context: "single", Text: d.text,
				Intent: logic.DeleteIntent{Kind: "all-agents"}, Invalidate: e.Queries.SkillsWritten,
			})
			if err == nil && res.Verdict != "removed" {
				why := res.Message
				if why == "" {
					why = t.T("failedToDeleteSkill")
				}
				err = errors.New(why)
			}
			e.Post(func() {
				it.busy.Set("")
				it.confirm.Set("")
				if err != nil {
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("withheldSkillsDeleteFailed", "name", name), Description: err.Error()})
					return
				}
				d.toast(kit.StatusSuccess, t.T("withheldSkillsDeleted", "name", name))
			})
		}()
	}

	d.show(func(open *ui.Signal[bool]) {
		withheld := page.Use(e, query.WithheldSkills(e.API, scope, projectPath))
		// Nothing left to say, so the dialog goes with its row.
		ui.Watch(func() bool { st := withheld.State(); return st.HasData && len(st.Data) == 0 }, func(none, _ bool) {
			if none {
				open.Set(false)
			}
		})
		one := func(sk api.SkillResponse) {
			it := item(sk.Name)
			path := deref(sk.SourcePath)
			idle := func() bool { return it.busy.Get() == "" }
			ui.Column().Style(s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.BorderColor(kit.Separator), s.Align(s.Stretch)).Children(func() {
				kit.Text(sk.Name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
				if about := deref(sk.Description); about != "" {
					kit.Text(about, kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space0_5), s.MaxLines(2))
				}
				kit.Text(t.T("withheldSkillsPickAgents"), kit.TextXS, kit.LineXS, kit.Muted).Style(s.MarginTop(kit.Space2), s.MarginBottom(kit.Space1))
				kit.DynamicOn(func() string {
					var ids []string
					for _, a := range ui.Untrack(usable) {
						ids = append(ids, a.ID)
					}
					return strings.Join(ids, " ")
				}, func(string) {
					ui.Row().Style(s.Wrap(true), s.Gap(kit.Space3)).Children(func() {
						for _, a := range ui.Untrack(usable) {
							kit.CheckboxXS(box(it, a.ID), a.DisplayName, kit.CheckOptions{}).
								Label(sk.Name + " " + a.DisplayName).Disabled(func() bool { return !idle() })
						}
					})
				})
				ui.Row().Style(s.MarginTop(kit.Space3), s.Gap(kit.Space2), s.Justify(s.End)).Children(func() {
					kit.DynamicOn(it.confirm.Get, func(confirming string) {
						if confirming != "" {
							kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("cancel"), func() { it.confirm.Set("") }).
								Disabled(func() bool { return !idle() })
							kit.PendingButton(kit.Destructive, kit.ButtonSm, "", t.T("withheldSkillsConfirmDelete"),
								func() bool { return it.busy.Get() == "delete" }, func() { remove(sk.Name) }).
								Disabled(func() bool { return !idle() || len(usable()) == 0 })
							return
						}
						kit.Button(kit.Ghost, kit.ButtonSm, "", t.T("delete"), func() { it.confirm.Set("yes") }).
							Disabled(func() bool { return !idle() })
						kit.PendingButton(kit.Primary, kit.ButtonSm, "", t.T("withheldSkillsGrant"),
							func() bool { return it.busy.Get() == "grant" }, func() { grant(sk.Name, path) }).
							Disabled(func() bool { return !idle() || path == "" || len(picked(it)) == 0 })
					})
				})
			})
		}
		kit.IconModal(open, kit.ModalOptions{Title: t.T("withheldSkillsTitle"), Width: dialogWidth, Close: t.T("menu.close")}, "ExclamationTriangle", kit.Warning, func() {
			ui.Column().Style(bodyInset, s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				kit.Text(t.T("withheldSkillsExplain"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginBottom(kit.Space3))
				if st := ui.Untrack(withheld.State); st.Err != nil && !st.HasData {
					d.loadFailed(st.Err, func() { withheld.Refetch() })
					return
				}
				kit.DynamicOn(func() string {
					var names []string
					for _, sk := range withheld.State().Data {
						names = append(names, sk.Name)
					}
					return strings.Join(names, "\x00")
				}, func(string) {
					ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
						for _, sk := range slices.Clone(ui.Untrack(withheld.State).Data) {
							one(sk)
						}
					})
				})
			})
		}, func() {
			kit.Button(kit.Secondary, 44, "", t.T("withheldSkillsClose"), func() { open.Set(false) })
		})
	})
}
