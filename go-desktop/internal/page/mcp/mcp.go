// Package mcp is the MCP servers page (pages/settings/mcp-servers.tsx), with the
// selection in ?server=.
package mcp

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// panel is what the right side shows instead of the selected server: "create",
// "import", or "edit" of the group key. The zero panel shows the server.
type panel struct{ kind, key string }

type view struct {
	e      *page.Env
	route  *ui.Route
	mcps   *page.Query[[]api.McpResponse]
	stars  *page.Query[[]string]
	search *ui.Signal[string]
	sel    *page.Selection
	multi  *ui.Signal[bool]
	panel  *ui.Signal[panel]
}

// View shows the page.
func View(e *page.Env, r *ui.Route) {
	v := &view{
		e: e, route: r, search: ui.NewSignal(""), sel: page.NewSelection(), multi: ui.NewSignal(false),
		panel: ui.NewSignal(panel{}),
		mcps:  page.Use(e, query.McpList(e.API, "global", "")),
		stars: page.Use(e, query.StarredMCPs(e.Store)),
	}
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.DynamicOn(v.stage, func(stage string) {
			switch stage {
			case "loading":
				loading()
			case "error":
				v.failed()
			default:
				v.body()
			}
		})
	})
}

func (v *view) stage() string {
	a, q := v.e.Agents(), v.mcps.State()
	switch {
	case q.HasData && a.Loaded:
		return "data"
	case a.Err != nil, q.Err != nil && !q.HasData && !q.Fetching:
		return "error"
	}
	return "loading"
}

// loading is App.tsx's SkillsPageSkeleton.
func loading() {
	ui.Row().Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(
			s.Width(320), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
		).Children(func() { kit.Spinner(24) })
	})
}

// failed is the error boundary's card, which says why under its details.
func (v *view) failed() {
	t := v.e.T
	err := v.e.Agents().Err
	if err == nil {
		err = v.mcps.State().Err
	}
	why := ""
	if err != nil {
		why = reason(err)
	}
	ui.Column().Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
		errorCard(kit.ErrorLabels{
			Title: t.T("errorBoundaryTitle"), Description: t.T("errorBoundaryDescription"),
			Retry: t.T("retry"), Details: t.T("errorBoundaryDetailsToggle"),
		}, why, func() {
			v.e.RetryAgents()
			v.mcps.Refetch()
		})
	})
}

// groups are all the servers, merged by what they run. As in React, a write to a
// group reaches every copy, those of disabled or unavailable agents included;
// only the list and the agent chips leave those out.
func (v *view) groups() []page.McpGroup {
	return page.GroupMcps(v.mcps.State().Data, func(string) bool { return true })
}

func (v *view) group(key string) (page.McpGroup, bool) {
	groups := v.groups()
	if i := slices.IndexFunc(groups, func(g page.McpGroup) bool { return g.Key == key }); i >= 0 {
		return groups[i], true
	}
	return page.McpGroup{}, false
}

// active is the key of the server the right side is about: the one in ?server=,
// or the first one, "" for none.
func (v *view) active() string {
	groups := v.groups()
	key := v.route.Query("server")
	if key == "" {
		if len(groups) == 0 {
			return ""
		}
		return groups[0].Key
	}
	if slices.ContainsFunc(groups, func(g page.McpGroup) bool { return g.Key == key }) {
		return key
	}
	return ""
}

// capable lists the usable agents that take MCP servers.
func (v *view) capable() []api.AgentInfo {
	var out []api.AgentInfo
	for _, a := range v.e.Agents().UsableInfo() {
		if logic.SupportsMcp(a) {
			out = append(out, a)
		}
	}
	return out
}

// marked are the rows that look selected.
func (v *view) marked() []string {
	if keys := v.sel.Keys(); len(keys) > 0 {
		return keys
	}
	if key := v.active(); key != "" && !v.multi.Get() {
		return []string{key}
	}
	return nil
}

func (v *view) show(key string) {
	v.panel.Set(panel{})
	v.e.Router.Replace("/mcp?server=" + url.QueryEscape(key))
}

func (v *view) open(kind string) {
	v.sel.Set()
	v.e.Router.Replace("/mcp")
	v.panel.Set(panel{kind: kind})
}

// done leaves a create or import panel, for the server it made if any.
func (v *view) done(key string) {
	if key != "" {
		v.sel.Set()
		v.show(key)
		return
	}
	v.panel.Set(panel{})
}

// written makes the server lists stale and waits for the ones on screen. It is
// called off the UI thread after every write, failed ones included: those may
// have written part of it.
func (v *view) written() {
	v.e.Queries.Invalidate(query.Key{"mcps"}, false)
	<-v.e.Queries.RefetchAfterWrite(query.Key{"mcps"})
}

// run does work off the UI thread, then refreshes the lists and calls then on
// the UI thread.
func (v *view) run(work func(ctx context.Context), then func()) {
	go func() {
		work(context.Background())
		v.written()
		v.e.Post(then)
	}()
}

func (v *view) toast(status kit.Status, title, description string) {
	v.e.Toast(kit.ToastOptions{Status: status, Title: title, Description: description})
}

func (v *view) body() {
	bulk := v.newBulk()
	ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
		ui.Column().Style(
			s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
		).Children(func() {
			page.SearchHeader(v.search, v.e.T.T("searchServers"), v.actions)
			v.staleNotice()
			ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() { ui.Dynamic(v.list) })
			count := func() int {
				if !v.multi.Get() {
					return 0
				}
				return len(v.sel.Keys())
			}
			// The bar is wider than the column and centered over it, cut at the
			// page's edge; within the column alone it would be squeezed.
			ui.Box().Style(s.Position(s.Absolute), s.Left(-kit.Space10), s.Right(-kit.Space10), s.Bottom(0)).PassThrough(true).Children(func() {
				page.FloatingBar(v.e.T, count, func() int { return len(v.groups()) }, bulk.manage, nil, bulk.remove)
			})
		})
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			ui.DynamicOn(v.panel.Get, func(p panel) {
				switch p.kind {
				case "create":
					v.createPanel()
				case "import":
					v.importPanel()
				case "edit":
					v.editPanel(p.key)
				default:
					v.detailPane()
				}
			})
		})
	})
	bulk.dialogs()
}

// staleNotice says that the list could not be refreshed, which the list alone
// would not show.
func (v *view) staleNotice() {
	why := func() string {
		if q := v.mcps.State(); q.Err != nil && !q.Fetching {
			return reason(q.Err)
		}
		return ""
	}
	ui.DynamicOn(why, func(message string) {
		if message == "" {
			return
		}
		t := v.e.T
		ui.Column().Style(s.PaddingX(kit.Space2), s.PaddingBottom(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: message,
				Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), v.mcps.Refetch) },
			})
		})
	})
}

func (v *view) actions() {
	t := v.e.T
	ui.DynamicOn(v.multi.Get, func(on bool) {
		icon, label, color := "RectangleStack", t.T("multiSelect"), kit.Muted
		if on {
			icon, label, color = "CheckCircle", t.T("doneSelecting"), kit.Accent
		}
		b := kit.IconButton(icon, 16, 32, color, label, func() {
			v.multi.Set(!on)
			if on {
				v.sel.Set()
			}
		})
		if on {
			b.Style(s.Background(kit.AccentSoft))
		}
	})
	add := kit.IconButton("Plus", 16, 32, kit.DefaultForeground, t.T("addMcpServer"), nil)
	add.Disabled(func() bool { return len(v.capable()) == 0 })
	kit.Dropdown(add, []kit.MenuItem{
		{Label: t.T("manualCreation"), OnClick: func() { v.open("create") }},
		{Label: t.T("importFromJson"), OnClick: func() { v.open("import") }},
	})
	ui.DynamicOn(func() bool { return v.mcps.State().Fetching }, func(busy bool) {
		b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, t.T("refreshServers"), v.mcps.Refetch)
		if busy {
			kit.Spin(b, time.Second)
		}
	})
}

// shown are the groups the list shows, in Fuse's order with the starred first.
func (v *view) shown() []page.McpGroup {
	listed := page.GroupMcps(v.mcps.State().Data, v.e.Agents().Usable)
	return page.ShownMcps(rank(listed, v.search.Get()), "", v.stars.State().Data)
}

// click is use-multi-select.ts over the page's two modes.
func (v *view) click(key string, ordered []string, mods ui.Modifiers) {
	multi := v.multi.Peek()
	v.sel.Set(v.marked()...)
	v.sel.Click(key, ordered, mods, multi, false)
	if !multi {
		v.show(key)
	}
	switch n := len(v.sel.Keys()); {
	case n > 1 && !multi:
		v.multi.Set(true)
	case n == 0 && multi:
		v.multi.Set(false)
	}
}

// detailPane is the selected server, or what to do when there is none.
func (v *view) detailPane() {
	ui.DynamicOn(v.active, func(key string) {
		if key == "" {
			v.noSelection()
			return
		}
		outside := func() bool {
			q := strings.TrimSpace(v.search.Get())
			return q != "" && !slices.ContainsFunc(rank(v.groups(), q), func(g page.McpGroup) bool { return g.Key == key })
		}
		ui.Show(outside, func() {
			ui.Column().Style(
				s.Padding(kit.Space3), s.Align(s.Stretch), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
			).Children(func() {
				kit.Notice(kit.NoticeOptions{
					Status: kit.StatusAccent, Description: v.e.T.T("mcpOutsideSearchResults"),
					Action: func() {
						kit.Button(kit.Secondary, kit.ButtonSm, "", v.e.T.T("clearSearch"), func() { v.search.Set("") }).
							Style(s.MarginTop(-kit.Space1)) // mt-2 here, not the Notice's 12
					},
				})
			})
		})
		v.detail(key)
	})
}

func (v *view) noSelection() {
	t := v.e.T
	ui.DynamicOn(func() bool { return len(v.capable()) > 0 }, func(capable bool) {
		kit.Centered().Style(s.Grow(1)).Children(func() {
			if !capable {
				kit.Text(t.T("noTargetAgents"), kit.TextSm, kit.LineSm, kit.Muted)
				return
			}
			ui.Column().Style(s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
				kit.Text(t.T("selectServer"), kit.TextSm, kit.LineSm, kit.Muted)
				kit.Text(t.T("orCreateNew"), kit.TextXS, kit.LineXS, kit.Muted)
			})
			kit.SpacedButton(kit.Primary, kit.ButtonMd, kit.Space2, "Plus", t.T("addMcpServer"), func() { v.open("create") })
		})
	})
}
