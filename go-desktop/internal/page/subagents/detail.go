package subagents

// components/sub-agent-detail.tsx and the delete the page does for it.

import (
	"context"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func (v *view) detail(key string) {
	t := v.e.T
	confirm := ui.NewSignal(false)
	manage := v.manageDialog(key)
	transfer := v.transferDialog(key)
	// name is the one asked about, as it was when the dialog opened.
	name := ""
	ask := func() {
		if g, ok := v.data.Peek().group(key); ok {
			name = g.primary().Name
			confirm.Set(true)
		}
	}
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			d := v.data.Get()
			g, ok := d.group(key)
			if !ok {
				v.nothingChosen()
				return
			}
			first := g.primary()
			shown := slices.DeleteFunc(slices.Clone(g.items), func(item api.SubAgentResponse) bool {
				return item.Agent != nil && !d.agents.Usable(*item.Agent)
			})
			agent := func(item api.SubAgentResponse) string {
				if item.Agent == nil {
					return "default"
				}
				return *item.Agent
			}
			var roster, ids []string
			for _, a := range d.agents.Info {
				roster = append(roster, a.ID)
			}
			for _, item := range shown {
				ids = append(ids, agent(item))
			}
			ids = logic.SortAgents(ids, roster)
			ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
					kit.Card().Children(func() {
						ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Start), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
								kit.Line(first.Name, kit.TextXl, kit.LineXl, kit.Foreground).
									Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
								if first.Description != nil && *first.Description != "" {
									kit.Text(*first.Description, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(kit.Space1))
								}
							})
							ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								iconButton("Pencil", t.T("editSubAgent"), kit.Muted, func() { v.panel.Set(panel{editPanel, key}) })
								iconButton("Trash", t.T("deleteSubAgent"), kit.Danger, ask)
							})
						})
						if len(ids) > 0 {
							kit.Section(t.T("agents"), func() {
								ui.Row().Style(s.Wrap(true), s.Gap(kit.Space2)).Children(func() {
									for _, id := range ids {
										agentChip(id, d.agents.Name(id))
									}
								})
							})
						}
						ui.Row().Style(
							s.Wrap(true), s.Gap(kit.Space3), s.PaddingTop(kit.Space4), s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
						).Children(func() {
							kit.Button(kit.Secondary, kit.ButtonMd, "DocumentDuplicate", t.T("transfer"), func() {
								// Without an agent there is nothing to copy from.
								if first.Agent != nil {
									transfer.show()
								}
							})
							kit.Button(kit.Primary, kit.ButtonMd, "Plus", t.T("addToAgent"), manage.show)
						})
					})
					if first.Instruction == nil || *first.Instruction == "" {
						v.instruction.Set(false)
					} else {
						label := t.T("subAgentInstruction")
						kit.AccordionGroup([]kit.FoldItem{{Title: label, Open: v.instruction, Body: func() {
							ui.Box().Style(
								s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
							).Children(func() {
								ui.Text(*first.Instruction).Style(
									s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Foreground),
								).Selectable()
							})
						}}})
					}
				})
			})
		})
	})

	kit.WarningModal(confirm, kit.ModalOptions{Title: t.T("deleteSubAgent"), Close: t.T("menu.close")}, func() {
		ui.Text(t.T("deleteSubAgentConfirm", "name", name))
	}, func() {
		kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { confirm.Set(false) }).Disabled(v.deleting.Get)
		kit.PendingButton(kit.Destructive, 44, "", t.T("deleteSubAgent"), v.deleting.Get, func() {
			v.delete(key, func() { confirm.Set(false) })
		}).Style(s.MinWidth(s.Px(120)))
	})
	manage.build()
	transfer.build()
}

// iconButton is a 44 DIP ghost button, muted until hovered.
func iconButton(icon, label string, hover s.Color, click func()) {
	b := ui.ButtonBase().Style(
		s.Width(44), s.Height(44), s.Radius(22), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(kit.Default)), s.Pressed(s.Scale(.97)),
	).Label(label).Tooltip(label).OnClick(click)
	b.Group()
	b.Children(func() {
		mark := kit.Icon(icon, 16, kit.Muted)
		if hover == kit.Danger {
			mark.Style(s.GroupHover(s.TextColor(hover)))
		}
	})
}

// agentChip is HeroUI's soft chip holding an agent's mark and name.
func agentChip(id, name string) {
	kit.Chip(kit.DefaultSoft, 32).Style(s.PaddingLeft(kit.Space1), s.PaddingRight(kit.Space3), s.Gap(kit.Space1_5)).Children(func() {
		page.AgentIcon(id, name, page.IconSM, false)
		kit.Line(name, kit.TextXS, kit.LineXS, kit.DefaultForeground).Style(s.FontWeight(s.Medium))
	})
}

// delete removes the sub-agent from every agent that has it.
func (v *view) delete(key string, done func()) {
	t := v.e.T
	g, ok := v.data.Peek().group(key)
	if !ok || v.deleting.Peek() {
		return
	}
	items := slices.DeleteFunc(slices.Clone(g.items), func(item api.SubAgentResponse) bool { return item.Agent == nil })
	v.deleting.Set(true)
	go func() {
		_, errs := each(items, func(item api.SubAgentResponse) (struct{}, error) {
			return struct{}{}, v.e.API.DeleteSubAgent(context.Background(), item.Name, *item.Agent, scopeOf(item), v.root)
		})
		var failures []logic.BulkFailedItem
		for i, item := range items {
			if errs[i] != nil {
				failures = append(failures, logic.BulkFailedItem{Name: item.Name, Agent: *item.Agent, Error: errs[i].Error()})
			}
		}
		// As React, the outcome does not wait for the lists to be read again.
		defer v.e.Queries.SubAgentsWritten()
		v.e.Post(func() {
			v.deleting.Set(false)
			done()
			if len(failures) > 0 {
				count, names := logic.BulkFailureItemsLabel(failures)
				v.danger(t.T("bulkDeleteFailedItems", "count", count, "items", names), "")
				return
			}
			// The project's page says nothing, as React.
			if v.root == "" {
				v.success(t.T("subAgentDeleted"))
			}
			if p := v.panel.Peek(); p.key == key {
				v.panel.Set(panel{})
			}
		})
	}()
}
