package inference

// ProviderModelsEditor of inference-providers.tsx.

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

type model struct {
	name     *ui.Signal[string]
	selected *ui.Signal[bool]
}

func newModel(name string, selected bool) *model {
	return &model{ui.NewSignal(name), ui.NewSignal(selected)}
}

// models are the rows of the editor. blank is the row an empty list shows,
// which joins the list once something is typed or ticked in it.
type models struct {
	list  []*model
	blank *model
	rev   *ui.Signal[int] // changes when rows come or go
}

func newModels(names []string) *models {
	m := &models{blank: newModel("", true), rev: ui.NewSignal(0)}
	for _, name := range names {
		m.list = append(m.list, newModel(name, true))
	}
	return m
}

func (m *models) set(list []*model) {
	// A row left behind in the placeholder does not come back.
	if len(list) == 0 && slices.Contains(m.list, m.blank) {
		m.blank = newModel("", true)
	}
	m.list = list
	m.rev.Set(m.rev.Peek() + 1)
}

// all follows the rows coming and going.
func (m *models) all() []*model {
	m.rev.Get()
	return m.list
}

// shown are the rows the editor draws, those whose name holds query.
func (m *models) shown(query string) []*model {
	list := m.all()
	if len(list) == 0 {
		return []*model{m.blank}
	}
	query = strings.ToLower(strings.TrimSpace(query))
	return slices.DeleteFunc(slices.Clone(list), func(r *model) bool {
		return query != "" && !strings.Contains(strings.ToLower(r.name.Peek()), query)
	})
}

// chosen are the names to save: those of the ticked rows that have one.
func (m *models) chosen() (names []string) {
	for _, r := range m.all() {
		if name := strings.TrimSpace(r.name.Get()); r.selected.Get() && name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (m *models) ticked() (n int) {
	for _, r := range m.all() {
		if r.selected.Get() {
			n++
		}
	}
	return n
}

// problem is why the rows cannot be saved, "" when they can.
func (v *view) modelsProblem(m *models) string {
	names := m.chosen()
	if len(names) == 0 {
		return v.e.T.T("validationProviderModelsRequired")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if key := strings.ToLower(name); seen[key] {
			return v.e.T.T("validationProviderModelNameUnique")
		} else {
			seen[key] = true
		}
	}
	return ""
}

type group struct {
	prefix string // before the "/", "" for the uncategorized
	rows   []*model
}

func groupModels(rows []*model) []group {
	var groups []group
	for _, r := range rows {
		name := strings.TrimSpace(r.name.Peek())
		prefix := ""
		if i := strings.IndexByte(name, '/'); i > 0 && i < len(name)-1 {
			prefix = name[:i]
		}
		i := slices.IndexFunc(groups, func(g group) bool { return g.prefix == prefix })
		if i < 0 {
			i = len(groups)
			groups = append(groups, group{prefix: prefix})
		}
		groups[i].rows = append(groups[i].rows, r)
	}
	order := collate.New(language.Und)
	slices.SortStableFunc(groups, func(a, b group) int {
		switch {
		case a.prefix == "":
			return 1
		case b.prefix == "":
			return -1
		}
		return order.CompareString(a.prefix, b.prefix)
	})
	return groups
}

// editor shows the rows. fetch gives the preset's models, nil without a
// preset; problem is the message under the list, "" for none. It returns the
// search field, whose Enter must not submit the form.
func (v *view) editor(m *models, fetch func() []string, hasPreset func() bool, problem func() string) *ui.TextInputElement {
	t := v.e.T
	query := ui.NewSignal("")
	open := map[string]*ui.Signal[bool]{}
	batch := ui.NewSignal(false)
	var search *ui.TextInputElement

	add := func() {
		list := m.list
		m.set(append(slices.Clone(list), newModel("", true)))
	}
	pull := func() {
		if !hasPreset() {
			return
		}
		fetched := fetch()
		have := map[string]bool{}
		var next []*model
		for _, r := range m.list {
			if name := strings.TrimSpace(r.name.Peek()); name != "" {
				have[name] = true
				next = append(next, r)
			}
		}
		added := 0
		for _, name := range fetched {
			if !have[name] {
				next = append(next, newModel(name, false))
				added++
			}
		}
		m.set(next)
		if added == 0 {
			v.success(t.T("fetchProviderModelsSuccessNoNew", "total", len(fetched)))
			return
		}
		v.success(t.T("fetchProviderModelsSuccess", "added", added, "total", len(fetched)))
	}
	remove := func(gone func(*model) bool) {
		m.set(slices.DeleteFunc(slices.Clone(m.list), gone))
	}

	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Justify(s.SpaceBetween), s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
			kit.Label(t.T("providerModels"))
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				b := kit.Button(kit.Tertiary, kit.ButtonSm, "CloudArrowDown", t.T("fetchProviderModels"), pull)
				b.Disabled(func() bool { return !hasPreset() })
				ui.Effect(func() {
					if hasPreset() {
						b.Tooltip("")
					} else {
						b.Tooltip(t.T("fetchProviderModelsRequiresPreset"))
					}
				})
				kit.Button(kit.Secondary, kit.ButtonSm, "Plus", t.T("addProviderModel"), add)
			})
		})
		var field ui.Element
		field, search = kit.SearchFieldSecondary(query, t.T("searchProviderModelsPlaceholder"))
		field.Style(s.Grow(0), s.Basis(s.Auto), s.NoShrink(true))
		field.Disabled(func() bool { return len(m.all()) == 0 })
		search.Label(t.T("searchProviderModels"))

		v.selectAll(m, query, batch, remove)

		ui.ScrollView().Style(s.MaxHeight(420), s.Gap(kit.Space2), s.PaddingRight(kit.Space1), s.Align(s.Stretch)).Children(func() {
			// Made anew when rows come or go or the search changes, not while a
			// name is typed, which would take the focus from its field.
			kit.DynamicOn(func() string {
				var b strings.Builder
				for _, r := range m.shown(query.Get()) {
					fmt.Fprintf(&b, "%p ", r)
				}
				return b.String()
			}, func(string) {
				rows := m.shown(query.Peek())
				if len(rows) == 0 {
					kit.Text(t.T("noProviderModelsMatch"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Padding(kit.Space2, kit.Space1))
					return
				}
				groups := groupModels(rows)
				if len(m.list) == 0 || len(groups) < 2 {
					for _, r := range rows {
						v.modelRow(m, r, false, remove)
					}
					return
				}
				items := make([]kit.FoldItem, len(groups))
				for i, g := range groups {
					label := g.prefix
					if label == "" {
						label = t.T("providerModelGroupUncategorized")
					}
					if open[g.prefix] == nil {
						open[g.prefix] = ui.NewSignal(true)
					}
					items[i] = kit.FoldItem{
						Title: label, Open: open[g.prefix],
						Head: func() {
							kit.Line(label, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
							ui.Text(func() string {
								selected := 0
								for _, r := range g.rows {
									if r.selected.Get() {
										selected++
									}
								}
								if selected > 0 {
									return t.T("providerModelGroupCountWithSelected", "selected", selected, "total", len(g.rows))
								}
								return t.T("providerModelGroupCount", "count", len(g.rows))
							}).Style(smallMuted(), s.MarginLeft(kit.Space2)) // the accordion has 8px on the right
						},
						Body: func() {
							ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
								for _, r := range g.rows {
									v.modelRow(m, r, true, remove)
								}
							})
						},
					}
				}
				kit.QuietAccordion(items).Style(s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary))
			})
		})
		ui.Show(func() bool { return problem() != "" }, func() {
			ui.Text(problem).Style(s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Danger))
		})
	})

	kit.DynamicOn(m.ticked, func(n int) {
		kit.AlertDialog(batch, kit.AlertOptions{
			Title: t.T("confirmDeleteProviderModels"), Body: t.T("confirmDeleteProviderModelsBody", "count", n),
			Width: 420, Danger: true, Cancel: t.T("cancel"), Confirm: t.T("delete"), Close: t.T("menu.close"),
			OnConfirm: func() {
				remove(func(r *model) bool { return r.selected.Peek() })
				batch.Set(false)
			},
		})
	})
	return search
}

// selectAll ticks every row the search shows, and offers to delete the ticked.
func (v *view) selectAll(m *models, query *ui.Signal[string], batch *ui.Signal[bool], remove func(func(*model) bool)) {
	t := v.e.T
	// filtered are the rows there are that the search shows.
	filtered := func() []*model {
		if len(m.all()) == 0 {
			return nil
		}
		return m.shown(query.Get())
	}
	state := ui.NewSignal(ui.CheckOff)
	compute := func() ui.CheckState {
		rows, ticked := filtered(), 0
		for _, r := range rows {
			if r.selected.Get() {
				ticked++
			}
		}
		switch {
		case ticked == 0:
			return ui.CheckOff
		case ticked == len(rows):
			return ui.CheckOn
		}
		return ui.CheckMixed
	}
	ui.Watch(compute, func(now, _ ui.CheckState) { state.Set(now) })

	ui.Row().Style(s.MinHeight(32), s.Justify(s.SpaceBetween), s.Gap(kit.Space3), s.Align(s.Center), s.PaddingX(kit.Space1)).Children(func() {
		ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
			box := kit.CheckboxMixed(state, "", kit.CheckOptions{Secondary: true})
			box.Label(func() string {
				if state.Get() == ui.CheckOn {
					return t.T("deselectAllProviderModels")
				}
				return t.T("selectAllProviderModels")
			})
			box.Disabled(func() bool { return len(filtered()) == 0 })
			box.OnClick(func() {
				rows := filtered()
				on := compute() != ui.CheckOn
				for _, r := range rows {
					r.selected.Set(on)
				}
				state.Set(compute())
			})
			ui.Text(func() string {
				return t.T("selectedProviderModelsCount", "selected", m.ticked(), "total", len(m.all()))
			}).Style(smallMuted())
		})
		kit.DynamicOn(m.ticked, func(n int) {
			if n > 0 {
				kit.Button(kit.Destructive, kit.ButtonSm, "Trash", t.T("deleteSelectedProviderModels", "count", n), func() { batch.Set(true) })
			}
		})
	})
}

func (v *view) modelRow(m *models, r *model, grouped bool, remove func(func(*model) bool)) {
	t := v.e.T
	// The placeholder joins the list with what is first put into it.
	join := func() {
		if len(m.list) == 0 && r == m.blank {
			m.set([]*model{r})
		}
	}
	ui.Watch(r.selected.Get, func(on, _ bool) {
		if !on {
			join()
		}
	})
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		box := kit.Checkbox(r.selected, "", kit.CheckOptions{Secondary: !grouped})
		box.Style(s.AlignSelf(s.Center))
		box.Label(func() string {
			name := r.name.Get()
			if name == "" {
				name = t.T("providerModelName")
			}
			return t.T("selectProviderModel", "name", name)
		})
		in := kit.Input(r.name, !grouped)
		in.Placeholder(t.T("providerModelNamePlaceholder"))
		in.Label(t.T("providerModelName"))
		in.Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.MarginY(kit.Space1_5))
		in.OnChange(join)
		iconButton(button{
			icon: "Trash", label: t.T("remove"), mark: kit.Muted,
			disabled: func() bool { return len(m.all()) == 0 },
			click:    func() { remove(func(other *model) bool { return other == r }) },
		})
	})
}
