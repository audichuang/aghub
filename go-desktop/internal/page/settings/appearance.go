package settings

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

var (
	themes    = []string{"light", "dark", "system"}
	languages = []string{"en", "zh-Hans", "zh-Hant"}
)

var sidebarIcons = map[string]string{
	"mcp": "Server", "inferenceProviders": "Key", "skills": "BookOpen", "coverage": "TableCells",
	"skillsSh": "SquaresPlus", "subAgents": "CpuChip", "plugins": "PuzzlePiece",
}

func (v *view) appearance() {
	t := v.e.T
	card().Children(func() {
		setting(t.T("theme"), t.T("themeDescription"), v.theme)
		setting(t.T("language"), t.T("languageDescription"), v.language)
	})
	v.sidebar()
}

func (v *view) theme() {
	t := v.e.T
	stored, err := v.e.Store.Theme()
	if err != nil || !slices.Contains(themes, stored) {
		stored = "system"
	}
	chosen := ui.NewSignal(slices.Index(themes, stored))
	kit.ToggleGroup(chosen, t.T("theme"), []kit.ToggleItem{
		{Icon: "Sun", Label: t.T("light")},
		{Icon: "Moon", Label: t.T("dark")},
		{Icon: "ComputerDesktop", Label: t.T("system")},
	}).Style(s.AlignSelf(s.Center))
	// Watch runs at once too, which must neither apply nor save anything.
	last := chosen.Peek()
	ui.Watch(chosen.Get, func(i, _ int) {
		if i == last {
			return
		}
		last = i
		v.h.ApplyTheme(themes[i])
		if err := v.e.Store.SetTheme(themes[i]); err != nil {
			v.failure(err.Error())
		}
	})
}

// shown is the language of the strings on screen, which the stored preference
// is not when the app follows the system.
func shown(t i18n.Table) string {
	for _, tag := range []string{"zh-Hant", "zh-Hans"} {
		if t.T("languageDescription") == i18n.Load(tag).T("languageDescription") {
			return tag
		}
	}
	return "en"
}

func (v *view) language() {
	t := v.e.T
	current := shown(t)
	chosen := ui.NewSignal(current)
	name := func(tag string) string {
		switch tag {
		case "zh-Hans":
			return t.T("chineseSimplified")
		case "zh-Hant":
			return t.T("chineseTraditional")
		}
		return t.T("english")
	}
	ui.Box().Style(s.Width(160), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		kit.SelectBox(chosen, languages, kit.SelectOptions{Secondary: true, NoMark: true, Name: name}).Label(t.T("language"))
	})
	ui.Watch(chosen.Get, func(tag, _ string) {
		if tag == current {
			return
		}
		current = tag
		if err := v.e.Store.SetLanguage(tag); err != nil {
			v.failure(err.Error())
		}
		// After this handler: the whole view is made anew.
		v.e.Post(func() {
			page.SetLanguage(t, tag)
			v.h.ApplyLanguage(tag)
		})
	})
}

func (v *view) sidebar() {
	t := v.e.T
	q := page.Use(v.e, query.SidebarItems(v.e.Store))
	phase := func() int {
		state := q.State()
		switch {
		case state.Err != nil:
			return 2
		case !state.HasData:
			return 0
		}
		return 1
	}
	kit.DynamicOn(phase, func(phase int) {
		card().Children(func() {
			switch phase {
			case 0:
				spinner(128)
			case 2:
				// The controls go: showing the defaults as the user's own
				// settings would invite saving over what could not be read.
				v.alert(t.T("sidebarLoadError"), q.Refetch)
			default:
				v.sidebarList(q)
			}
		})
	})
}

func (v *view) sidebarList(q *page.Query[[]logic.SidebarItem]) {
	t := v.e.T
	items := func() []logic.ResolvedSidebarItem { return logic.ResolveSidebarItems(q.State().Data) }
	change := func(message string, to func([]logic.SidebarItem) []logic.SidebarItem) bool {
		if err := v.e.Queries.ChangeSidebar(v.e.Store, to); err != nil {
			v.failure(t.T(message)) //keys: sidebarSaveError sidebarResetError
			return false
		}
		return true
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space4)).Children(func() {
		texts(t.T("sidebar"), t.T("sidebarDescription"))
		kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("resetSidebar"), func() {
			change("sidebarResetError", func([]logic.SidebarItem) []logic.SidebarItem { return logic.DefaultSidebarItems() })
		})
	})
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		ui.For(items, func(i logic.ResolvedSidebarItem) string { return i.ID }, func(item logic.ResolvedSidebarItem) {
			name := t.T(item.LabelKey) //keys: mcpServers inferenceProviders skills coverage skillsSh subAgents claudeCodePlugins
			at := func() int {
				return slices.IndexFunc(items(), func(i logic.ResolvedSidebarItem) bool { return i.ID == item.ID })
			}
			ui.Row().Style(
				s.Gap(kit.Space3), s.Align(s.Center), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.RadiusSm+2),
				s.BorderWidth(1), s.BorderColor(kit.Border), s.Background(kit.SurfaceSecondary),
			).Children(func() {
				checked := ui.NewSignal(item.Visible)
				box := kit.Checkbox(checked, "", kit.CheckOptions{Secondary: true}).Label(name)
				box.Style(s.Grow(1), s.MinWidth(s.Px(0)), s.AlignSelf(s.Center))
				box.Children(func() {
					ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
						kit.Icon(sidebarIcons[item.ID], 16, kit.Muted)
						kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
					})
				})
				box.Disabled(func() bool {
					visible := 0
					for _, i := range items() {
						if i.Visible {
							visible++
						}
					}
					return item.Visible && visible == 1
				})
				box.OnChange(func() {
					on := checked.Peek()
					if !change("sidebarSaveError", func(c []logic.SidebarItem) []logic.SidebarItem {
						return logic.SetSidebarVisibility(c, item.ID, on)
					}) {
						checked.Set(!on)
					}
				})
				ui.Row().Style(s.Gap(kit.Space1)).Children(func() {
					arrow := func(icon, label, tip, direction string, end func() bool) {
						kit.IconOnly(kit.Ghost, kit.ButtonSm, icon, t.T(label, "name", name), func() { //keys: moveSidebarItemUp moveSidebarItemDown
							change("sidebarSaveError", func(c []logic.SidebarItem) []logic.SidebarItem {
								return logic.MoveSidebarItem(c, item.ID, direction)
							})
						}).Tooltip(t.T(tip)).Disabled(end) //keys: moveUp moveDown
					}
					arrow("ChevronUp", "moveSidebarItemUp", "moveUp", "up", func() bool { return at() == 0 })
					arrow("ChevronDown", "moveSidebarItemDown", "moveDown", "down", func() bool { return at() == len(items())-1 })
				})
			})
		})
	})
	kit.Text(t.T("sidebarMinimumVisibleHint"), kit.TextXS, kit.LineXS, kit.Muted)
}

// alert is HeroUI's danger Alert: the reason over its retry, unlike the one line
// banner of failed.
func (v *view) alert(message string, retry func()) {
	ui.Row().Role(ui.RoleAlert).Label(message).Style(
		s.Background(kit.Surface), s.Radius(kit.RadiusCard), s.Shadow(kit.SurfaceShadow),
		s.Padding(kit.Space3, kit.Space5), s.Gap(kit.Space5), s.Align(s.Start),
	).Children(func() {
		// An icon centers itself unless told otherwise, whatever the row says.
		kit.Icon("Danger", 16, kit.DangerSoftForeground).Style(s.MarginTop(kit.Space1), s.AlignSelf(s.Start))
		ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Start), s.Grow(1), s.Basis(s.Px(0))).Children(func() {
			kit.Text(message, kit.TextSm, kit.LineSm, kit.Muted)
			kit.Button(kit.Secondary, kit.ButtonSm, "", v.e.T.T("retry"), retry)
		})
	})
}
