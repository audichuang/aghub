package plugins

// components/plugin-market-dialog.tsx and plugin-market/market-table.tsx and
// market-plugin-row.tsx.

import (
	"context"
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

const allCategories = "__all__"

// market is the dialog's state, which outlives the dialog being closed.
type market struct {
	open             *ui.Signal[bool]
	tab              *ui.Signal[int]
	search, category *ui.Signal[string]
	// ticked are the plugins checked to install, each a signal that stays.
	ticked map[string]*ui.Signal[bool]
	// manual are the groups the user left open, nil until they touched one.
	manual   []string
	installs logic.PluginInstalls
	// floor is the earliest the clock reads once a timer of installs has fired.
	floor time.Time

	sources sources
}

func (m *market) init() {
	m.open, m.tab = ui.NewSignal(false), ui.NewSignal(0)
	m.search, m.category = ui.NewSignal(""), ui.NewSignal(allCategories)
	m.ticked = map[string]*ui.Signal[bool]{}
	m.sources.init()
}

// reset is what closing the dialog forgets. Installs go on.
func (m *market) reset() {
	m.search.Set("")
	m.category.Set(allCategories)
	m.manual = nil
	clear(m.ticked)
	m.sources.text.Set("")
}

func (m *market) now() time.Time {
	if now := time.Now(); now.After(m.floor) {
		return now
	}
	return m.floor
}

func (m *market) state(id string) string { return m.installs.State(id, m.now()) }

func (m *market) tick(id string) *ui.Signal[bool] {
	if m.ticked[id] == nil {
		m.ticked[id] = ui.NewSignal(false).OwnedWrite()
	}
	return m.ticked[id]
}

// listing is what the dialog shows of the market.
type listing struct {
	all, filtered []api.CCPluginMarketResponse
	installed     map[string]bool
}

func (v *view) listing(all []api.CCPluginMarketResponse) listing {
	m := &v.market
	category := m.category.Get()
	if category == allCategories {
		category = ""
	}
	l := listing{
		all:       all,
		filtered:  logic.FilterMarketPlugins(all, m.search.Get(), category, m.installs.Transient()),
		installed: map[string]bool{},
	}
	for _, p := range v.plugins() {
		l.installed[p.ID] = true
	}
	return l
}

func (v *view) marketDialog() {
	m, t := &v.market, v.e.T
	ui.Watch(m.open.Get, func(open, _ bool) {
		if !open {
			m.reset()
		}
	})
	// sm:max-w-5xl, max-h-[80vh]
	kit.SheetModal(m.open, t.T("pluginMarket"), t.T("menu.close"), 1024, 80, func() {
		all := page.Use(v.e, query.PluginMarket(v.e.API))
		// Modal.Body reaches 3px past the dialog's padding.
		ui.Column().Style(
			s.Padding(kit.Space3_5, 13, kit.Space2_5, 13), s.Gap(kit.Space2), s.Align(s.Stretch),
			s.MinHeight(s.Px(0)), s.Shrink(1),
		).Children(func() {
			kit.FullTabs(m.tab, t.T("pluginMarketTabs"), t.T("pluginMarketTabPlugins"), t.T("pluginMarketTabMarketplaces"))
			// Tabs.Panel
			ui.Column().Style(s.Padding(kit.Space2), s.Align(s.Stretch), s.MinHeight(s.Px(0)), s.Shrink(1)).Children(func() {
				kit.DynamicOn(m.tab.Get, func(tab int) {
					if tab == 1 {
						v.sourcesTab()
						return
					}
					v.pluginsTab(all)
				})
			})
		})
		v.marketFooter(all)
	})
}

func (v *view) marketFooter(all *page.Query[[]api.CCPluginMarketResponse]) {
	t := v.e.T
	ui.Row().Style(
		s.Padding(kit.Space2, kit.Space4), s.Gap(kit.Space3), s.Align(s.Center), s.NoShrink(true),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			ui.Dynamic(func() {
				st := all.State()
				// Nothing read yet is not "0 available".
				if !st.HasData {
					return
				}
				l := v.listing(st.Data)
				shown := t.T("availablePluginsCount", "count", len(l.all))
				if len(l.filtered) != len(l.all) {
					shown = t.T("showingPluginsCount", "filtered", len(l.filtered), "total", len(l.all))
				}
				kit.Text(shown, kit.TextXS, kit.LineXS, kit.Muted)
				kit.Text("·", kit.TextXS, kit.LineXS, kit.Muted)
				kit.Text(t.T("installedPluginsCount", "count", logic.InstalledPluginsCount(l.all, v.installScope())),
					kit.TextXS, kit.LineXS, kit.Muted)
			})
		})
		kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("menu.close"), func() { v.market.open.Set(false) })
	})
}

func (v *view) categoryLabel(category string) string {
	t := v.e.T
	if category == allCategories {
		return t.T("all")
	}
	key, fallback := logic.PluginCategoryLabel(category)
	if label := t.T(key); label != key { //keys: pluginCategories.automation pluginCategories.database pluginCategories.deployment pluginCategories.design pluginCategories.development pluginCategories.learning pluginCategories.location pluginCategories.math pluginCategories.migration pluginCategories.monitoring pluginCategories.productivity pluginCategories.search pluginCategories.security pluginCategories.testing pluginCategories.utility pluginCategories.writing
		return label
	}
	return fallback
}

func (v *view) pluginsTab(all *page.Query[[]api.CCPluginMarketResponse]) {
	m, t := &v.market, v.e.T
	ui.Column().Style(s.Gap(kit.Space2_5), s.Align(s.Stretch), s.MinHeight(s.Px(0)), s.Shrink(1)).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			kit.SearchFieldSecondary(m.search, t.T("searchPlugins"))
			// The options of a SelectBox are fixed as it is made.
			kit.DynamicOn(func() string {
				return strings.Join(logic.PluginCategories(all.State().Data), "\x00")
			}, func(joined string) {
				options := []string{allCategories}
				if joined != "" {
					options = append(options, strings.Split(joined, "\x00")...)
				}
				// min-w-32 max-w-40
				ui.Box().Style(s.MinWidth(128), s.MaxWidth(160), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
					kit.SelectBox(m.category, options, kit.SelectOptions{Secondary: true, NoMark: true, Name: v.categoryLabel}).
						Label(t.T("pluginMarketCategory"))
				})
			})
		})
		// The scroll view stays while what it holds is made anew, or every answer
		// would scroll back to the top.
		ui.ScrollView().Style(s.Shrink(1), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() { v.table(all) })
			})
		})
		ui.Dynamic(func() {
			if st := all.State(); st.HasData {
				v.installBar(v.listing(st.Data))
			}
		})
	})
}

func (v *view) table(all *page.Query[[]api.CCPluginMarketResponse]) {
	m, t := &v.market, v.e.T
	middle := func(body func()) {
		ui.Column().Style(s.Padding(kit.Space12, 0), s.Gap(kit.Space3), s.Align(s.Center), s.Justify(s.Center)).Children(body)
	}
	st := all.State()
	if !st.HasData {
		if st.Err == nil {
			middle(func() { kit.Spinner(32) })
			return
		}
		middle(func() {
			kit.Icon("ExclamationCircle", 40, kit.Danger)
			kit.Text(st.Err.Error(), kit.TextSm, kit.LineSm, kit.Muted).Role(ui.RoleAlert).Label(st.Err.Error())
			kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), all.Refetch)
		})
		return
	}
	// A refresh that failed keeps what was read, and says why.
	if st.Err != nil {
		v.failure(st.Err, all.Refetch)
	}
	l := v.listing(st.Data)
	if len(l.filtered) == 0 {
		middle(func() { kit.Text(t.T("noPluginsFound"), kit.TextSm, kit.LineSm, kit.Muted) })
		return
	}
	groups := logic.GroupMarketPlugins(l.filtered)
	// Read here: an accordion's body runs where nothing is followed.
	plugins, scope := v.plugins(), v.installScope()
	search := m.search.Peek()
	expanded := logic.ExpandedMarketGroups(groups, search, m.manual, l.installed)
	folds := make([]kit.FoldItem, len(groups))
	for i, g := range groups {
		folds[i] = kit.FoldItem{
			Title: g.Label, Bare: true,
			Open: openSignal(slices.Contains(expanded, g.Key), func(open bool) bool {
				if search != "" {
					return true
				}
				if open != slices.Contains(expanded, g.Key) {
					m.manual = logic.ToggleSelection(expanded, g.Key)
				}
				return open
			}),
			Head: func() { groupHead(g.Label, g.IsGithub, len(g.Items)) },
			Body: func() {
				ui.Column().Style(s.Align(s.Stretch)).Children(func() {
					for _, entry := range g.Items {
						if installed, ok := find(plugins, entry.ID); ok {
							v.installedRow(entry, installed, scope)
						} else {
							v.availableRow(entry)
						}
					}
				})
			},
		}
	}
	kit.PlainAccordion(folds).Style(s.Padding(kit.Space1))
}

func (v *view) installBar(l listing) {
	m, t := &v.market, v.e.T
	installable := logic.InstallablePlugins(l.filtered, l.installed, m.state)
	if len(installable) == 0 {
		return
	}
	selected := func() []string {
		var ids []string
		for _, id := range installable {
			if m.tick(id).Get() {
				ids = append(ids, id)
			}
		}
		return ids
	}
	install := func(ids []string) {
		for _, id := range ids {
			m.tick(id).Set(false)
		}
		v.install(l.filtered, ids)
	}
	ui.Row().Style(
		s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
	).Children(func() {
		ui.Text(func() string {
			if n := len(selected()); n > 0 {
				return t.T("pluginSelectedCount", "count", n)
			}
			return t.T("pluginInstallableCount", "count", len(installable))
		}).Style(s.Grow(1), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Muted))
		kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("pluginInstallSelected"), func() { install(selected()) }).
			Disabled(func() bool { return len(selected()) == 0 })
		kit.Button(kit.Primary, kit.ButtonSm, "", t.T("pluginInstallAll"), func() { install(installable) })
	})
}

// install installs one after another, as concurrent `claude plugin install`
// runs contend. Each says how it went; one failure stops none of the rest.
func (v *view) install(listed []api.CCPluginMarketResponse, ids []string) {
	m, t := &v.market, v.e.T
	scope := v.installScope()
	var queue []api.CCPluginMarketResponse
	for _, p := range listed {
		if slices.Contains(ids, p.ID) && m.state(p.ID) == "" {
			queue = append(queue, p)
		}
	}
	// next is the UI thread's part between two installs.
	var next func()
	next = func() {
		for len(queue) > 0 && m.state(queue[0].ID) != "" {
			queue = queue[1:]
		}
		if len(queue) == 0 {
			return
		}
		p := queue[0]
		queue = queue[1:]
		m.installs.MarkInstalling(p, m.now())
		v.e.Changed()
		go func() {
			var via api.ZIPNote
			_, err := v.e.API.InstallPlugin(via.Context(context.Background()), api.CCPluginInstallRequest{PluginID: p.ID, Scope: scope})
			if err == nil {
				v.e.Queries.PluginsWritten()
			}
			v.e.Post(func() {
				if err != nil {
					m.installs.Clear(p.ID)
					v.danger(err.Error(), "")
				} else {
					v.success(page.ViaZIP(t, t.T("pluginInstalled", "id", p.ID), &via), "")
					done := m.now()
					wait := m.installs.MarkInstalled(p.ID, done)
					v.window.After(wait, func() {
						// Timers need not fire in the order of their deadlines: never go back.
						if end := done.Add(wait); end.After(m.floor) {
							m.floor = end
						}
						v.e.Changed()
					})
				}
				next()
			})
		}()
	}
	next()
}

// rowFrame is a row of the market: a 16px column, the plugin, its installs and
// its actions.
func (v *view) rowFrame(entry api.CCPluginMarketResponse, lead, badge, actions func()) {
	ui.Row().Style(s.Padding(kit.Space1_5, kit.Space4), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Box().Style(s.Width(kit.Space4), s.NoShrink(true)).Children(lead)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Line(entry.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1), s.MinWidth(s.Px(0)))
				badge()
			})
			if entry.Description != "" {
				kit.Text(entry.Description, kit.TextXS, kit.LineXS, kit.Muted).Style(s.MaxLines(2), s.MarginTop(kit.Space0_5))
			}
		})
		kit.Line(compactCount(entry.Installs, v.language()), kit.TextXS, kit.LineXS, kit.Muted).
			Style(s.Width(56), s.NoShrink(true), s.TextAlign(s.End))
		ui.Row().Style(s.Width(112), s.NoShrink(true), s.Gap(kit.Space1), s.Align(s.Center), s.Justify(s.End)).Children(actions)
	})
}

// installedRow acts on p where it is installed, or where the market installs
// when it names no scope.
func (v *view) installedRow(entry api.CCPluginMarketResponse, p api.CCPluginResponse, installScope string) {
	t := v.e.T
	scope := displayScope(p)
	if len(p.Scopes) == 0 {
		scope = installScope
	}
	v.rowFrame(entry, func() {}, func() {
		kit.TextChip(kit.Default, t.T("pluginStateInstalled"))
	}, func() {
		if p.SourceInfo.CanReinstall {
			b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, t.T("updatePlugin"), func() { v.update(p, scope) }).
				Label(t.T("updatePlugin") + " " + entry.Name)
			if v.busy["update "+p.ID] {
				b.Disabled(true)
				kit.Spin(b, time.Second)
			}
		}
		trash := kit.IconButton("Trash", 16, 32, kit.Danger, t.T("uninstallPlugin"), func() { v.askUninstall(p, scope, entry.Name) }).
			Label(t.T("uninstallPlugin") + " " + entry.Name)
		trash.Disabled(v.busy["uninstall "+p.ID])
		v.enableSwitch(p, entry.Name)
	})
}

func (v *view) availableRow(entry api.CCPluginMarketResponse) {
	m, t := &v.market, v.e.T
	state := m.state(entry.ID)
	v.rowFrame(entry, func() {
		box := kit.Checkbox(m.tick(entry.ID), "", kit.CheckOptions{}).Label(t.T("select") + " " + entry.Name)
		box.Disabled(state == "installed")
	}, func() {}, func() {
		if state == "installed" {
			kit.Icon("CheckCircle", 20, kit.Success).Role(ui.RoleImage).Label(t.T("installed") + " " + entry.Name)
			return
		}
		installing := state == "installing"
		icon := "ArrowDownTray"
		if installing {
			icon = "Spinner"
		}
		kit.BusyButton(kit.Secondary, kit.ButtonSm, icon, t.T("install"), func() bool { return installing }, func() {
			v.install([]api.CCPluginMarketResponse{entry}, []string{entry.ID})
		}).Label(t.T("install") + " " + entry.Name).Style(s.Grow(1)).Disabled(installing)
	})
}
