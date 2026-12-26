package plugins

// components/plugin-market/marketplaces-panel.tsx.

import (
	"context"
	_ "embed"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// refreshFloor keeps a fast refresh turning long enough to be seen.
const refreshFloor = 600 * time.Millisecond

// sources is the state of the marketplaces tab.
type sources struct {
	// text is what is typed to add, kept while the tab is away.
	text        *ui.Signal[string]
	adding      bool
	updatingAll bool
	updating    map[string]bool
	removing    map[string]bool
}

func (m *sources) init() {
	m.text = ui.NewSignal("")
	m.updating, m.removing = map[string]bool{}, map[string]bool{}
}

// locked is when the list is being refreshed, and takes no other write.
func (m *sources) locked() bool { return m.updatingAll || len(m.updating) > 0 }

// claudecode-color.svg of @lobehub/icons-static-svg, which marks the official
// marketplace.
//
//go:embed claudecode.svg
var claudeCodeSVG []byte

var claudeCode = ui.MustParseSVG(claudeCodeSVG)

// reveal shows a folder in the file manager; tests replace it.
var reveal = mygo.Shell.ShowItemInFolder

func (v *view) sourcesTab() {
	listed := page.Use(v.e, query.Marketplaces(v.e.API))
	ui.Column().Style(
		s.MinHeight(256), s.MaxHeight(416), s.Align(s.Stretch), s.Shrink(1), s.Overflow(s.Clip),
	).Children(func() {
		v.addForm(listed)
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(func() { v.marketplaces(listed) })
		})
	})
}

func (v *view) addForm(listed *page.Query[api.CCMarketplaceListResponse]) {
	m, t := &v.market.sources, v.e.T
	blank := func() bool { return strings.TrimSpace(m.text.Get()) == "" }
	held := func() bool { v.e.Version(); return m.locked() }
	ui.Column().Style(
		s.Padding(kit.Space2_5), s.Align(s.Stretch), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Separator.Alpha(.5)),
	).Children(func() {
		kit.Form(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.End)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
					kit.Field(t.T("marketplaceAddLabel"), kit.FieldOptions{
						Disabled: func() bool { v.e.Version(); return m.adding || m.locked() },
					}, func() ui.Element {
						in := kit.Input(m.text, true)
						in.Placeholder(t.T("marketplaceAddPlaceholder"))
						return in.Element
					})
				})
				// React dims the button while it adds, with no spinner.
				kit.Button(kit.Primary, kit.ButtonSm, "Plus", t.T("marketplaceAddSubmit"), v.addMarketplace).Style(s.Height(36), s.NoShrink(true)).
					Disabled(func() bool { return blank() || held() || m.adding })
				kit.BusyButton(kit.Secondary, kit.ButtonSm, "ArrowPath", t.T("marketplaceRefreshAll"),
					func() bool { v.e.Version(); return m.updatingAll }, func() { v.refreshAll(listed.State().Data.Marketplaces) }).Style(s.Height(36), s.NoShrink(true)).
					Disabled(func() bool { return held() || len(listed.State().Data.Marketplaces) == 0 })
			})
		}, v.addMarketplace)
	})
}

func (v *view) marketplaces(listed *page.Query[api.CCMarketplaceListResponse]) {
	t := v.e.T
	middle := func(body func()) {
		ui.Column().Style(
			s.MinHeight(s.Fill), s.Padding(kit.Space12), s.Gap(kit.Space6), s.Align(s.Center), s.Justify(s.Center),
		).Children(body)
	}
	note := func(icon string, color s.Color, text string) {
		ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Center)).Children(func() {
			kit.Icon(icon, 32, color)
			kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
		})
	}
	st := listed.State()
	if !st.HasData {
		if st.Err == nil {
			middle(func() { kit.Spinner(32) })
			return
		}
		middle(func() {
			note("ExclamationCircle", kit.Danger, st.Err.Error())
			kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), listed.Refetch)
		})
		return
	}
	if st.Err != nil {
		v.failure(st.Err, listed.Refetch)
	}
	rows := st.Data.Marketplaces
	if len(rows) == 0 {
		middle(func() { note("CircleStack", kit.Muted, t.T("marketplaceNoneTitle")) })
		return
	}
	ui.Column().Style(s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		kit.Table(t.T("pluginMarketTabMarketplaces"),
			[]kit.Column{{Title: t.T("name")}, {Title: t.T("actions"), Width: 104, End: true, HideTitle: true}},
			rows, func(m api.CCMarketplaceEntryResponse) string { return m.Name },
			func(entry api.CCMarketplaceEntryResponse, col int) {
				if col == 0 {
					v.marketplaceName(entry)
					return
				}
				v.marketplaceActions(entry)
			})
	})
}

func (v *view) marketplaceName(entry api.CCMarketplaceEntryResponse) {
	c := ui.Current()
	ui.Column().Style(s.PaddingY(kit.Space0_5), s.Gap(kit.Space0_5), s.Align(s.Stretch), s.MinWidth(s.Px(0))).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			kit.Line(entry.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1), s.MinWidth(s.Px(0)))
			link := logic.MarketplaceSourceLink(entry.Name, entry.Source)
			if link.Text == "" {
				return
			}
			b := ui.ButtonBase().Style(s.Gap(kit.Space1), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).
				Label(link.Text).OnClick(func() {
				if link.Icon == "folder" {
					v.revealFolder(link.Target)
					return
				}
				v.openURL(c, link.Target)
			})
			b.Children(func() {
				switch link.Icon {
				case "claude":
					// An Image keeps the mark's own color, which an Icon would not.
					ui.Image(claudeCode).Style(s.Width(14), s.Height(14), s.NoShrink(true)).AccessHidden(true)
				case "github":
					kit.Icon("GitHub", 14, kit.Muted)
				case "folder":
					kit.Icon("FolderOutline", 14, kit.Muted)
				default:
					kit.Icon("GlobeAltOutline", 14, kit.Muted)
				}
				kit.Line(link.Text, kit.TextXS, kit.LineXS, kit.Muted)
			})
		})
		// 16.5 inherited, less the row's border, which HeroUI lays over the cell.
		kit.Line(entry.InstallLocation, 11, 15.5, kit.Muted.Alpha(.8)).Style(s.Font("monospace"))
	})
}

// revealFolder says so when the folder is not there, where the file manager
// would do nothing.
func (v *view) revealFolder(path string) {
	if _, err := os.Stat(path); err != nil {
		v.danger(v.e.T.T("openFolder"), err.Error())
		return
	}
	reveal(path)
}

func (v *view) marketplaceActions(entry api.CCMarketplaceEntryResponse) {
	m, t := &v.market.sources, v.e.T
	name := entry.Name
	updating, removing := m.updating[name], m.removing[name]
	ui.Row().Style(s.Gap(kit.Space1), s.Justify(s.End)).Children(func() {
		b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, t.T("marketplaceRefresh"), func() { v.refreshOne(name) }).
			Label(t.T("marketplaceRefresh") + " " + name)
		b.Disabled(updating || m.updatingAll || removing)
		if updating {
			kit.Spin(b, time.Second)
		}
		if logic.MarketplaceProtected(name) {
			return
		}
		if removing {
			ui.Box().Style(s.Width(32), s.Height(32), s.Align(s.Center), s.Justify(s.Center), s.Radius(16), s.Background(kit.Default)).
				Children(func() { kit.SpinnerColor(16, kit.Danger) })
			return
		}
		x := kit.IconButton("Trash", 16, 32, kit.Danger, t.T("marketplaceRemove"), func() { v.removeMarketplace(name) }).
			Label(t.T("marketplaceRemove") + " " + name).Style(s.Background(kit.Default))
		x.Disabled(updating || m.updatingAll)
	})
}

func (v *view) addMarketplace() {
	m, t := &v.market.sources, v.e.T
	source := strings.TrimSpace(m.text.Peek())
	if source == "" || m.adding || m.locked() {
		return
	}
	scope := v.installScope()
	m.adding = true
	v.e.Changed()
	go func() {
		var via api.ZIPNote
		answer, err := v.e.API.AddMarketplace(via.Context(context.Background()),
			api.CCMarketplaceAddRequest{Source: source, Scope: scope, Sparse: []string{}})
		if err == nil {
			v.e.Queries.MarketplacesChanged()
		}
		v.e.Post(func() {
			m.adding = false
			if err != nil {
				v.danger(t.T("marketplaceAddFailed"), err.Error())
				return
			}
			m.text.Set("")
			name := source
			if answer.Marketplace != nil {
				name = answer.Marketplace.Name
			}
			v.success(page.ViaZIP(t, t.T("marketplaceAdded", "name", name), &via), "")
		})
	}()
}

func (v *view) removeMarketplace(name string) {
	m, t := &v.market.sources, v.e.T
	if m.removing[name] {
		return
	}
	m.removing[name] = true
	v.e.Changed()
	go func() {
		_, err := v.e.API.RemoveMarketplace(context.Background(), name)
		if err == nil {
			v.e.Queries.MarketplacesChanged()
		}
		v.e.Post(func() {
			delete(m.removing, name)
			if err != nil {
				v.danger(t.T("marketplaceRemoveFailed", "name", name), err.Error())
				return
			}
			v.success(t.T("marketplaceRemoved", "name", name), "")
		})
	}()
}

// refresh asks the server to update, keeps the marks up for refreshFloor and
// calls done on the UI thread.
func (v *view) refresh(name string, done func(error, *api.ZIPNote)) {
	v.e.Changed()
	go func() {
		start := time.Now()
		var via api.ZIPNote
		_, err := v.e.API.UpdateMarketplace(via.Context(context.Background()), name)
		if err == nil {
			v.e.Queries.MarketplacesChanged()
		}
		time.Sleep(refreshFloor - time.Since(start))
		v.e.Post(func() { done(err, &via) })
	}()
}

func (v *view) refreshOne(name string) {
	m, t := &v.market.sources, v.e.T
	if m.updating[name] || m.updatingAll {
		return
	}
	m.updating[name] = true
	v.refresh(name, func(err error, via *api.ZIPNote) {
		delete(m.updating, name)
		if err != nil {
			v.danger(t.T("marketplaceUpdateFailed"), name+": "+err.Error())
			return
		}
		v.success(page.ViaZIP(t, t.T("marketplaceUpdatedOne", "name", name), via), "")
	})
}

// refreshAll asks once, for the first one: the server updates every
// marketplace whichever is named, and concurrent runs of the CLI deadlock. When
// git did not get through, only the named one was done, or none: then each is
// refreshed by itself, so that each is offered its ZIP as one is.
func (v *view) refreshAll(listed []api.CCMarketplaceEntryResponse) {
	m, t := &v.market.sources, v.e.T
	if m.locked() || len(listed) == 0 {
		return
	}
	// Those a ZIP can serve go first: claude then has fewer to reach with git.
	rows := slices.Clone(listed)
	slices.SortStableFunc(rows, func(a, b api.CCMarketplaceEntryResponse) int {
		rank := func(row api.CCMarketplaceEntryResponse) int {
			if row.Source.Kind == "github" {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	m.updatingAll = true
	for _, row := range rows {
		m.updating[row.Name] = true
	}
	v.e.Changed()
	client, queries := v.e.API, v.e.Queries
	go func() {
		start := time.Now()
		var via api.ZIPNote
		ctx := via.Context(context.Background())
		var failed []string
		var done int
		_, err := client.UpdateMarketplace(ctx, rows[0].Name)
		if err == nil && !via.Used() && !via.Uploaded() {
			done = len(rows)
		} else {
			for i, row := range rows {
				if i > 0 {
					_, err = client.UpdateMarketplace(ctx, row.Name)
				}
				if err != nil {
					failed = append(failed, row.Name+": "+err.Error())
				} else {
					done++
				}
			}
		}
		if done > 0 {
			queries.MarketplacesChanged()
		}
		time.Sleep(refreshFloor - time.Since(start))
		v.e.Post(func() {
			clear(m.updating)
			m.updatingAll = false
			if len(failed) > 0 {
				v.danger(t.T("marketplaceUpdateFailed"), strings.Join(failed[:min(len(failed), 5)], "\n"))
			}
			if done > 0 {
				v.success(page.ViaZIP(t, t.T("marketplaceUpdated"), &via), t.T("marketplaceUpdatedCount", "count", done))
			}
		})
	}()
}
