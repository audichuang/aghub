package mcp

// components/mcp-detail.tsx.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// agentName is how the detail names an agent: its id capitalized.
func (v *view) agentName(agent *string) string {
	if deref(agent) == "" {
		return v.e.T.T("default")
	}
	return logic.Capitalize(*agent)
}

func (v *view) detail(key string) {
	t := v.e.T
	c := ui.Current()
	showHeaders, showEnv := ui.NewSignal(false), ui.NewSignal(false)
	copied := ui.NewSignal(0)
	group := func() page.McpGroup {
		g, _ := v.group(key)
		return g
	}
	deleting := v.deleteDialog(group)
	manage := v.newManage(group)
	transfer := v.newTransfer(group)

	star := func() {
		if err := v.e.Queries.ToggleMCPStar(v.e.Store, key); err != nil {
			v.toast(kit.StatusDanger, t.T("favoriteSaveError"), "")
		}
		v.e.Changed()
	}
	copyConfig := func() {
		first := group().Items[0]
		text, err := logic.McpImportJSON(first.Name, first.Transport)
		if err != nil {
			v.toast(kit.StatusDanger, t.T("copyConfigError"), err.Error())
			return
		}
		c.WriteClipboardThen(text, func(err error) {
			if err != nil {
				v.toast(kit.StatusDanger, t.T("copyConfigError"), "")
				return
			}
			v.toast(kit.StatusSuccess, t.T("copyConfigSuccess"), "")
			n := copied.Peek() + 1
			copied.Set(n)
			time.AfterFunc(2*time.Second, func() {
				v.e.Post(func() {
					if copied.Peek() == n {
						copied.Set(0)
					}
				})
			})
		})
	}

	// Everything the card shows: it is made anew when any of it changes, and
	// left alone by the refetches that change nothing.
	fingerprint := func() string {
		g := group()
		if len(g.Items) == 0 {
			return ""
		}
		items, _ := json.Marshal(g.Items)
		a := v.e.Agents()
		return fmt.Sprint(string(items), len(v.visible(g)), slices.Contains(v.stars.State().Data, key), copied.Get() > 0, showHeaders.Get(), showEnv.Get(), len(a.Info))
	}
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.DynamicOn(fingerprint, func(state string) {
				if state == "" {
					return
				}
				g := group()
				first := g.Items[0]
				kit.Card().Children(func() {
					ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
						kit.Text(first.Name, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
						ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
							icon, label, color := "StarOutline", t.T("starServer"), kit.Muted
							if slices.Contains(ui.Untrack(v.stars.State).Data, key) {
								icon, label, color = "Star", t.T("unstarServer"), kit.Warning
							}
							kit.IconButton(icon, 20, 44, color, label, star)
							kit.IconButton("Pencil", 16, 44, kit.Muted, t.T("editTooltip"), func() { v.panel.Set(panel{kind: "edit", key: key}) })
							kit.IconButton("Trash", 16, 44, kit.Muted, t.T("deleteTooltip"), deleting)
						})
					})
					ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch)).Children(func() {
						v.agentChips(g)
						v.transport(g, showHeaders, showEnv)
						ui.Row().Style(
							s.PaddingTop(kit.Space4), s.Gap(kit.Space3), s.Wrap(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
						).Children(func() {
							icon, label := "DocumentDuplicate", t.T("copyConfig")
							if copied.Peek() > 0 {
								icon, label = "CheckCircle", t.T("copied")
							}
							b := kit.Button(kit.Secondary, kit.ButtonMd, icon, label, copyConfig)
							if copied.Peek() > 0 {
								b.Style(s.TextColor(kit.Success))
							}
							kit.Button(kit.Secondary, kit.ButtonMd, "Plus", t.T("transfer"), transfer.show)
							kit.Button(kit.Primary, kit.ButtonMd, "Plus", t.T("addToAgent"), manage.show)
						})
					})
				})
			})
		})
	})
	manage.dialog()
	transfer.dialog()
}

func sectionTitle(text string) ui.Element {
	return kit.Line(strings.ToUpper(text), kit.TextXS, kit.LineXS, kit.Muted).
		Style(s.FontWeight(s.Medium), s.LetterSpacing(0.6)).Role(ui.RoleHeading)
}

// visible are the group's servers of usable agents.
func (v *view) visible(g page.McpGroup) []api.McpResponse {
	a := ui.Untrack(v.e.Agents)
	return slices.DeleteFunc(slices.Clone(g.Items), func(m api.McpResponse) bool {
		return deref(m.Agent) != "" && !a.Usable(*m.Agent)
	})
}

// agentChips is one chip per agent that runs the server.
func (v *view) agentChips(g page.McpGroup) {
	t := v.e.T
	items := v.visible(g)
	if len(items) == 0 {
		return
	}
	by := map[string][]api.McpResponse{}
	var ids []string
	names := map[string]bool{}
	for _, m := range items {
		id := deref(m.Agent)
		if _, ok := by[id]; !ok {
			ids = append(ids, id)
		}
		by[id] = append(by[id], m)
		names[m.Name] = true
	}
	var roster []string
	for _, a := range ui.Untrack(v.e.Agents).Info {
		roster = append(roster, a.ID)
	}
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			sectionTitle(t.T("agents"))
			if len(names) > 1 {
				kit.Text(t.T("mcpAliasSummary", "nameCount", len(names), "agentCount", len(ids)), kit.TextXS, kit.LineXS, kit.Muted)
			}
		})
		ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true)).Children(func() {
			for _, id := range logic.SortAgents(ids, roster) {
				items := by[id]
				label := v.agentName(items[0].Agent)
				off := !slices.ContainsFunc(items, func(m api.McpResponse) bool { return m.Enabled })
				bg := kit.DefaultSoft
				if off {
					bg = s.Transparent
				}
				chip := kit.Chip(bg, 32)
				chip.Style(s.PaddingRight(kit.Space3), s.Gap(kit.Space1_5))
				chip.Children(func() {
					page.AgentIcon(id, label, page.IconSM, false)
					kit.Line(label, kit.TextXS, kit.LineXS, kit.DefaultForeground).Style(s.FontWeight(s.Medium))
					if len(items) > 1 {
						kit.Text(fmt.Sprintf("(%d)", len(items)), kit.TextXS, kit.LineXS, kit.Muted)
					}
					if off {
						kit.Text("("+t.T("disabled")+")", kit.TextXS, kit.LineXS, kit.Warning)
					}
				})
				if len(items) > 1 {
					all := make([]string, len(items))
					for i, m := range items {
						all[i] = m.Name
					}
					chip.Tooltip(strings.Join(all, ", "))
				}
			}
		})
	})
}

func transportName(kind string) string {
	if kind == "streamable_http" {
		return "Streamable HTTP"
	}
	return kind
}

// labeled is a value under its label, as React's CodeBlock and MetaRow draw it.
func labeled(label string, padding float32, value func()) {
	ui.Column().Style(s.PaddingY(padding), s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
		kit.Line(strings.ToUpper(label), 11, 16, kit.Muted).Style(s.FontWeight(s.Medium), s.LetterSpacing(.3))
		value()
	})
}

// code is monospace text in a filled box.
func code(value string) ui.Element {
	box := ui.Column().Style(s.PaddingX(kit.Space3), s.PaddingY(kit.Space2), s.Align(s.Stretch), s.Background(kit.SurfaceSecondary))
	box.Children(func() {
		kit.Text(value, kit.TextXS, kit.LineSm, kit.Foreground).Style(s.Font("monospace")).Selectable()
	})
	return box
}

// moreButton is the small muted line that shows the rest of a list.
func moreButton(icon, label string, click func()) {
	b := ui.ButtonBase().Label(label).Style(s.AlignSelf(s.Start), s.Gap(kit.Space1), s.Align(s.Center), s.Cursor(s.CursorPointer))
	b.OnClick(click)
	b.Children(func() {
		kit.Icon(icon, 14, kit.Muted)
		kit.Line(label, kit.TextXS, kit.LineXS, kit.Muted)
	})
}

func (v *view) transport(g page.McpGroup, showHeaders, showEnv *ui.Signal[bool]) {
	t := v.e.T
	first := g.Items[0]
	tr := first.Transport
	ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			sectionTitle(t.T("transport"))
			kit.Text("("+transportName(tr.Type)+")", kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
		})
		if tr.Type == "stdio" {
			labeled(t.T("command"), 0, func() {
				code(strings.TrimSpace(tr.Command+" "+strings.Join(tr.Args, " "))).
					Style(s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Separator))
			})
		} else {
			url := []rune(tr.URL)
			if len(url) > 200 {
				url = append(url[:200], '.', '.', '.')
			}
			labeled(t.T("url"), kit.Space1, func() { code(string(url)).Style(s.Radius(kit.RadiusSm)) })
		}
		// React has a row for the timeout even without one, gap and all.
		timeout := first.Timeout
		if timeout == nil {
			timeout = tr.Timeout
		}
		if timeout != nil && *timeout != 0 {
			labeled(t.T("timeout"), kit.Space1, func() {
				kit.Text(t.T("timeoutSeconds", "seconds", *timeout), kit.TextSm, kit.LineSm, kit.Foreground).Selectable()
			})
		} else {
			ui.Box()
		}
	})
	values, show, title := tr.Env, showEnv, "envCount"
	if tr.Type != "stdio" {
		values, show, title = tr.Headers, showHeaders, "headersCount"
	}
	if values == nil || len(*values) == 0 {
		return
	}
	// The map has no order of its own.
	keys := slices.Sorted(maps.Keys(*values))
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		sectionTitle(t.T(title, "count", len(keys))) //keys: envCount headersCount
		shown := keys
		if !show.Peek() {
			shown = keys[:min(2, len(keys))]
		}
		ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
				for _, k := range shown {
					ui.Column().Style(
						s.PaddingX(kit.Space3), s.PaddingY(kit.Space2), s.Gap(kit.Space1), s.Align(s.Stretch), s.Radius(kit.Radius),
						s.BorderWidth(1), s.BorderColor(kit.Separator), s.Background(kit.SurfaceSecondary),
					).Children(func() {
						kit.Text(k, 11, 16, kit.Muted).Style(s.Font("monospace"))
						kit.Text((*values)[k], kit.TextXS, kit.LineSm, kit.Foreground).Style(s.Font("monospace")).Selectable()
					})
				}
			})
			if len(keys) > 2 {
				icon, label := "ChevronDown", t.T("showMore", "count", len(keys)-2)
				if show.Peek() {
					icon, label = "ChevronUp", t.T("showLess")
				}
				moreButton(icon, label, func() { show.Set(!show.Peek()) })
			}
		})
	})
}

// deleteDialog makes the confirmation and returns what opens it.
func (v *view) deleteDialog(group func() page.McpGroup) (show func()) {
	t := v.e.T
	open, pending := ui.NewSignal(false), ui.NewSignal(false)
	var target page.McpGroup
	remove := func() {
		items := target.Items
		pending.Set(true)
		var mu sync.Mutex
		var failed []string
		v.run(func(ctx context.Context) {
			var wg sync.WaitGroup
			for _, item := range items {
				scope := sourceScope(item.Source)
				var agents []string
				for _, other := range items {
					if sourceScope(other.Source) == scope && deref(other.Agent) != "" {
						agents = append(agents, *other.Agent)
					}
				}
				wg.Go(func() {
					agent := orDefault(item.Agent, "default")
					if err := v.e.API.DeleteMcp(ctx, item.Name, agent, scope, "", agents); err != nil {
						mu.Lock()
						defer mu.Unlock()
						failed = append(failed, agent+": "+reason(err))
					}
				})
			}
			wg.Wait()
		}, func() {
			pending.Set(false)
			if len(failed) > 0 {
				slices.Sort(failed)
				v.toast(kit.StatusDanger, t.T("deleteMcpError"), strings.Join(failed, "\n"))
				return
			}
			open.Set(false)
			v.toast(kit.StatusSuccess, t.T("deleteMcpSuccess"), "")
		})
	}
	kit.WarnModal(open, kit.ModalOptions{Title: t.T("deleteMcpServer"), Close: t.T("menu.close")}, func() {
		items := target.Items
		if len(items) == 0 {
			return
		}
		text := t.T("deleteMcpServerConfirm", "name", items[0].Name)
		if len(items) > 1 {
			names := make([]string, len(items))
			for i, m := range items {
				names[i] = v.agentName(m.Agent)
			}
			text = t.T("deleteMcpMultipleConfirm", "name", items[0].Name, "count", len(items), "agents", strings.Join(names, ", "))
		}
		ui.Text(text)
	}, func() {
		kit.Button(kit.Secondary, 44, "", t.T("cancel"), func() { open.Set(false) }).Disabled(pending.Get)
		kit.PendingButton(kit.Destructive, 44, "", t.T("deleteMcpServer"), pending.Get, remove).Style(s.MinWidth(120))
	})
	return func() {
		target = group()
		open.Set(true)
	}
}

func sourceScope(source *api.ConfigSource) string {
	if source != nil && *source == "project" {
		return "project"
	}
	return "global"
}

func orDefault(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}

// firstError is the error of the first failed row.
func firstError(results []api.OperationResultDto) error {
	for _, r := range results {
		if !r.Success && r.Error != nil {
			return errors.New(r.Agent + ": " + *r.Error)
		}
	}
	return nil
}
