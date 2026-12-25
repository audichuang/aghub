package plugins

// components/plugin-list.tsx.

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

func (v *view) listColumn() {
	t := v.e.T
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		page.SearchHeader(v.search, t.T("searchPlugins"), v.actions)
		// A refresh that failed keeps what was read, and says why.
		ui.Dynamic(func() {
			if err := v.list.State().Err; err != nil {
				ui.Column().Style(s.Padding(0, kit.Space3, kit.Space2, kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
					v.failure(err, v.list.Refetch)
				})
			}
		})
		ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() { ui.Dynamic(v.groups) })
		page.FloatingBar(t, func() int {
			if !v.multi.Get() {
				return 0
			}
			v.e.Version()
			return len(v.chosen())
		}, func() int {
			return len(v.plugins())
		}, nil, nil, v.askBulk)
	})
}

func (v *view) actions() {
	t := v.e.T
	kit.IconButton("Plus", 16, 32, kit.DefaultForeground, t.T("installFromMarket"), func() { v.market.open.Set(true) })
	kit.DynamicOn(v.multi.Get, func(on bool) {
		icon, label, color := "RectangleStack", t.T("multiSelect"), kit.Muted
		if on {
			icon, label, color = "CheckCircle", t.T("doneSelecting"), kit.Accent
		}
		b := kit.IconButton(icon, 16, 32, color, label, func() {
			if on {
				v.checked.Set()
			}
			v.multi.Set(!on)
		})
		if on {
			b.Style(s.Background(kit.AccentSoft))
		}
	})
	kit.DynamicOn(func() bool { return v.list.State().Fetching }, func(busy bool) {
		b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, t.T("refreshPlugins"), func() {
			v.e.Queries.Refetch([]string{"plugins"})
			v.e.Queries.Refetch([]string{"skills"})
		})
		if busy {
			b.Disabled(true)
			kit.Spin(b, time.Second)
		}
	})
}

// shown are the plugins matching the search.
//
// shortcut: the matches keep the list's order, where Fuse ranks them by score;
// port its scoring into logic when the order within a group matters.
func (v *view) shown(q string) []api.CCPluginResponse {
	all := v.sorted()
	if q == "" {
		return all
	}
	return slices.DeleteFunc(all, func(p api.CCPluginResponse) bool {
		description := ""
		if p.Description != nil {
			description = *p.Description
		}
		return !(logic.Matches(q, p.Name) || logic.Matches(q, p.ID) || logic.Matches(q, description))
	})
}

func (v *view) groups() {
	t := v.e.T
	q := v.search.Get()
	shown := v.shown(q)
	if len(shown) == 0 {
		ui.Column().Style(s.Padding(kit.Space6, kit.Space3), s.Gap(kit.Space1), s.Align(s.Center)).Children(func() {
			if q == "" {
				kit.Text(t.T("noPluginsInstalled"), kit.TextSm, kit.LineSm, kit.Muted)
				return
			}
			kit.Text(t.T("noPluginsMatch"), kit.TextSm, kit.LineSm, kit.Muted)
			kit.Text("\""+q+"\"", kit.TextXS, kit.LineXS, kit.Muted)
		})
		return
	}
	groups := logic.GroupByMarketplace(shown,
		func(p api.CCPluginResponse) string { return logic.PluginMarketplaceKey(p.ID) },
		func(p api.CCPluginResponse) (string, bool) {
			return cmp.Or(p.SourceInfo.Label, logic.PluginMarketplaceKey(p.ID), p.Source, "—"), p.SourceInfo.IsGithub
		})
	var ordered [][]string
	folds := make([]kit.FoldItem, len(groups))
	for i, g := range groups {
		ids := make([]string, len(g.Items))
		for j, p := range g.Items {
			ids[j] = p.ID
		}
		ordered = append(ordered, ids)
		folds[i] = kit.FoldItem{
			Title: g.Label, Bare: true,
			// A search opens every group, and a press on a title is ignored.
			Open: openSignal(q != "" || !v.collapsed[g.Key], func(open bool) bool {
				if q != "" {
					return true
				}
				v.collapsed[g.Key] = !open
				return open
			}),
			Head: func() { groupHead(g.Label, g.IsGithub, len(g.Items)) },
			Body: func() {
				ui.Column().Style(s.Padding(kit.Space1), s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
					for _, p := range g.Items {
						v.row(p, ordered[i])
					}
				})
			},
		}
	}
	ui.Column().Style(s.Padding(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		kit.PlainAccordion(folds)
	})
}

// openSignal starts as open and lets apply decide what a toggle leaves.
func openSignal(open bool, apply func(open bool) bool) *ui.Signal[bool] {
	signal := ui.NewSignal(open)
	ui.Watch(signal.Get, func(now, _ bool) {
		if keep := apply(now); keep != now {
			signal.Set(keep)
		}
	})
	return signal
}

func groupHead(label string, github bool, count int) {
	icon := "GlobeAlt"
	if github {
		icon = "GitHub"
	}
	kit.Icon(icon, 14, kit.Muted)
	kit.Line(label, kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
	kit.Line(fmt.Sprint(count), kit.TextXS, kit.LineXS, kit.Muted)
}

func (v *view) row(p api.CCPluginResponse, ordered []string) {
	t := v.e.T
	c := ui.Current()
	page.ListItem(p.Name, func() bool {
		if v.multi.Get() {
			v.e.Version()
			if len(v.chosen()) > 0 {
				return v.checked.Has(p.ID)
			}
		}
		return v.activeID() == p.ID
	}, func() { v.click(p.ID, ordered, c.Modifiers()) }, func() {
		kit.Icon("PuzzlePiece", 16, kit.Muted)
		kit.Line(p.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		color, state := kit.Muted, t.T("disabled")
		if p.Enabled {
			color, state = kit.Success, t.T("enabled")
		}
		ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.NoShrink(true), s.Background(color), s.MarginLeft(kit.Space1)).
			Role(ui.RoleImage).Label(state).Tooltip(state)
	}).Key(p.ID)
}

// click selects as the React list does: the highlighted plugin counts as
// selected, and checking a second one turns multi-select on.
func (v *view) click(id string, ordered []string, mods ui.Modifiers) {
	multi := v.multi.Peek()
	if !multi || len(v.chosen()) == 0 {
		if active := v.activeID(); active != "" {
			v.checked.Set(active)
		}
	}
	v.checked.Click(id, ordered, mods, multi, true)
	n := len(v.checked.Keys())
	if !multi {
		v.current.Set(id)
	}
	switch {
	case n > 1 && !multi:
		v.multi.Set(true)
	case n == 0 && multi:
		v.multi.Set(false)
	}
	v.e.Changed()
}
