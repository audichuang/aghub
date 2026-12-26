// Package plugins is the Claude Code plugins page (pages/plugins/index.tsx and
// the plugin components it shows).
package plugins

import (
	"context"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// view is what the page remembers while it shows. It is used on the UI thread.
type view struct {
	e      *page.Env
	window *ui.Context
	list   *page.Query[api.CCPluginListResponse]

	search  *ui.Signal[string]
	current *ui.Signal[string] // the plugin last clicked
	checked *page.Selection
	multi   *ui.Signal[bool]
	// collapsed are the marketplace groups closed by hand.
	collapsed map[string]bool
	// scope is the one picked in the detail of the plugin scopeOf.
	scopeOf, scope string
	// busy holds the writes in flight, as "update id".
	busy map[string]bool
	// expanded are the lists of variables and headers unfolded.
	expanded map[string]bool
	// copied is the server and mode whose copy button says so.
	copied       copyMark
	cancelCopied func()

	asking  *ui.Signal[*confirmation]
	askOpen *ui.Signal[bool]

	market market
}

// confirmation is one question of the confirm dialog.
type confirmation struct {
	title, confirm string
	body           func() string
	status         kit.Status
	run            func()
	// pending and disabled may be nil.
	pending, disabled func() bool
}

// View makes the page.
func View(e *page.Env, _ *ui.Route) {
	v := &view{
		e: e, window: ui.Current(), search: ui.NewSignal(""), current: ui.NewSignal(""), checked: page.NewSelection(), multi: ui.NewSignal(false),
		collapsed: map[string]bool{}, busy: map[string]bool{}, expanded: map[string]bool{},
		asking: ui.NewSignal[*confirmation](nil), askOpen: ui.NewSignal(false),
	}
	v.market.init()
	v.list = page.Use(e, query.Plugins(e.API))
	ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		type phase int
		const loading, failed, ready phase = 0, 1, 2
		kit.DynamicOn(func() phase {
			switch st := v.list.State(); {
			case st.HasData:
				return ready
			case st.Err != nil:
				return failed
			}
			return loading
		}, func(p phase) {
			switch p {
			case loading:
				// SkillsPageSkeleton: a spinner where the list will be.
				ui.Column().Style(
					s.Width(320), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
				).Children(func() { kit.Spinner(24) })
			case failed:
				// The list fails without the claude CLI, and only this route says so.
				cli := page.Use(e, query.PluginCliStatus(e.API))
				ui.Column().Style(s.Grow(1), s.Align(s.Stretch), s.Justify(s.Center)).Children(func() {
					ui.Dynamic(func() {
						if err := v.list.State().Err; err != nil {
							why := e.T.T("errorBoundaryDescription")
							if st := cli.State(); st.HasData && !st.Data.Installed && st.Data.Error != nil {
								why = *st.Data.Error
							}
							kit.ErrorState(kit.ErrorLabels{
								Title: e.T.T("errorBoundaryTitle"), Description: why,
								Retry: e.T.T("retry"), Details: e.T.T("errorBoundaryDetailsToggle"),
							}, err.Error(), func() {
								cli.Refetch()
								v.list.Refetch()
							})
						}
					})
				})
			case ready:
				v.listColumn()
				v.detailPane()
				v.marketDialog()
				// After the market: the last opened is on top.
				v.confirmDialog()
			}
		})
	})
}

// failure is the card of something that could not be read, with its reason.
func (v *view) failure(err error, retry func()) {
	kit.Notice(kit.NoticeOptions{
		Status: kit.StatusDanger, Title: v.e.T.T("errorBoundaryTitle"), Description: err.Error(),
		Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", v.e.T.T("retry"), retry) },
	})
}

func (v *view) plugins() []api.CCPluginResponse { return v.list.State().Data.Plugins }

func find(plugins []api.CCPluginResponse, id string) (api.CCPluginResponse, bool) {
	i := slices.IndexFunc(plugins, func(p api.CCPluginResponse) bool { return p.ID == id })
	if i < 0 {
		return api.CCPluginResponse{}, false
	}
	return plugins[i], true
}

// activeID is the plugin the detail shows, the first of the answer when the one
// clicked is gone, "" without plugins.
func (v *view) activeID() string {
	plugins, id := v.plugins(), v.current.Get()
	if _, ok := find(plugins, id); ok {
		return id
	}
	if len(plugins) == 0 {
		return ""
	}
	return plugins[0].ID
}

// sorted is the list's order: the enabled ones first, then by name.
func (v *view) sorted() []api.CCPluginResponse {
	c := collate.New(language.Und)
	out := slices.Clone(v.plugins())
	slices.SortStableFunc(out, func(a, b api.CCPluginResponse) int {
		if a.Enabled != b.Enabled {
			if a.Enabled {
				return -1
			}
			return 1
		}
		return c.CompareString(a.Name, b.Name)
	})
	return out
}

// chosen are the checked plugins still installed.
func (v *view) chosen() []api.CCPluginResponse {
	var out []api.CCPluginResponse
	for _, p := range v.plugins() {
		if v.checked.Has(p.ID) {
			out = append(out, p)
		}
	}
	return out
}

func scopeNames(p api.CCPluginResponse) []string {
	out := make([]string, len(p.Scopes))
	for i, s := range p.Scopes {
		out[i] = s.Scope
	}
	return out
}

// displayScope is the scope a plugin shows when none was picked.
func displayScope(p api.CCPluginResponse) string {
	names := scopeNames(p)
	if p.DisplayScope != nil && slices.Contains(names, *p.DisplayScope) {
		return *p.DisplayScope
	}
	if len(names) > 0 {
		return names[0]
	}
	return "global"
}

// scopeFor is the picked scope while p is installed there, else its own.
func (v *view) scopeFor(p api.CCPluginResponse) string {
	if v.scopeOf == p.ID && slices.Contains(scopeNames(p), v.scope) {
		return v.scope
	}
	return displayScope(p)
}

// installScope is where the market installs: the scope shown in the detail.
func (v *view) installScope() string {
	if p, ok := find(v.plugins(), v.activeID()); ok {
		return v.scopeFor(p)
	}
	return "global"
}

func (v *view) ask(c *confirmation) {
	v.asking.Set(c)
	v.askOpen.Set(true)
}

func (v *view) confirmDialog() {
	type shown struct {
		c    *confirmation
		body string
	}
	kit.DynamicOn(func() shown {
		c := v.asking.Get()
		if c == nil {
			return shown{}
		}
		v.e.Version() // the body counts what is chosen
		return shown{c, c.body()}
	}, func(q shown) {
		if q.c == nil {
			return
		}
		kit.AlertDialog(v.askOpen, kit.AlertOptions{
			Title: q.c.title, Body: q.body, Width: 420, Circle: q.c.status,
			Cancel: v.e.T.T("cancel"), Confirm: q.c.confirm,
			OnConfirm: q.c.run, Pending: q.c.pending, Disabled: q.c.disabled,
		})
	})
}

func (v *view) askBulk() {
	const key = "bulk"
	t := v.e.T
	v.ask(&confirmation{
		title: t.T("bulkDeleteConfirmTitle"), confirm: t.T("deleteSelected"), status: kit.StatusDanger,
		body:     func() string { return t.T("bulkUninstallPluginsConfirm", "count", len(v.chosen())) },
		pending:  func() bool { v.e.Version(); return v.busy[key] },
		disabled: func() bool { v.e.Version(); return len(v.chosen()) == 0 },
		run: func() {
			chosen := v.chosen()
			v.run(key, func(ctx context.Context) error {
				err := v.e.API.UninstallPlugins(ctx, chosen)
				v.e.Queries.PluginsRemoved()
				return err
			}, func(err error) {
				if err != nil {
					v.danger(t.T("bulkUninstallPluginsFailed", "error", err.Error()), "")
					return
				}
				v.success(t.T("pluginsUninstalled", "count", len(chosen)), "")
				current := v.current.Peek()
				if slices.ContainsFunc(chosen, func(p api.CCPluginResponse) bool { return p.ID == current }) {
					v.current.Set("")
				}
				v.checked.Set()
				v.multi.Set(false)
				v.scopeOf = ""
				v.askOpen.Set(false)
			})
		},
	})
}
