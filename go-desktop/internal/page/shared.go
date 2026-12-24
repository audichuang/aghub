package page

// The pieces several pages show: list-search-header, resource-section-header,
// agent-icons, agent-selector, scope-control, project-selector,
// result-status-item and multi-select-floating-bar.

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

// SearchHeader is the search field over a list, and the list's actions.
func SearchHeader(query *ui.Signal[string], label string, actions func()) {
	ui.Row().Style(s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		kit.SearchField(query, label)
		ui.Row().Style(s.Gap(kit.Space1)).Children(actions)
	})
}

// SectionHeader titles one kind of resource in a list.
func SectionHeader(icon, title string, count int) {
	ui.Row().Style(
		s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true), s.Background(kit.SurfaceSecondary),
	).Children(func() {
		kit.Icon(icon, 14, kit.Muted)
		kit.Line(strings.ToUpper(title), kit.TextXS, kit.LineXS, kit.Muted).
			Style(s.FontWeight(s.Medium), s.LetterSpacing(0.3), s.Grow(1), s.Basis(s.Px(0))).Role(ui.RoleHeading)
		if count > 0 {
			kit.TextChip(kit.Default, fmt.Sprint(count))
		}
	})
}

// ListItem is a row of a list: what HeroUI's ListBox.Item looks like, on the
// surface color while selected, which it follows.
func ListItem(label string, selected func() bool, click func(), body func()) ui.Element {
	item := ui.ButtonBase().Style(
		s.Height(36), s.PaddingX(kit.Space2), s.Gap(kit.Space2), s.Radius(kit.RadiusItem), s.Align(s.Center), s.Justify(s.Start),
		s.Hover(s.Background(kit.Default)), s.Cursor(s.CursorPointer), s.NoShrink(true), s.TextColor(kit.Foreground),
		s.Checked(s.Background(kit.Surface), s.TextColor(kit.Foreground)),
	)
	item.Label(label).Selected(selected).OnClick(click).Children(body)
	return item
}

//go:embed icons
var agentIcons embed.FS

var parsed sync.Map

// agentSVG is the mark of an agent, nil when the app ships none.
func agentSVG(id string) *ui.SVG {
	if v, ok := parsed.Load(id); ok {
		return v.(*ui.SVG)
	}
	var svg *ui.SVG
	for _, name := range []string{id, strings.ReplaceAll(id, "-", "_")} {
		if b, err := agentIcons.ReadFile("icons/" + name + ".svg"); err == nil {
			svg = ui.MustParseSVG(b) // embedded at build time
			break
		}
	}
	parsed.Store(id, svg)
	return svg
}

// Sizes of an AgentIcon: its box and the mark inside.
const (
	IconXS = 20
	IconSM = 32
	IconLG = 48
)

// AgentIcon is an agent's mark in a square of IconXS, IconSM or IconLG,
// framed with outline. An agent without a mark shows its initial.
func AgentIcon(id, name string, size float32, outline bool) ui.Element {
	svg := agentSVG(id)
	if svg == nil {
		first, _ := utf8.DecodeRuneInString(name)
		return kit.Avatar(name, strings.ToUpper(string(first)), max(size, kit.AvatarSm), false)
	}
	mark := map[float32]float32{IconXS: 14, IconSM: 20, IconLG: 32}[size]
	box := ui.Box().Style(
		s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(kit.RadiusSm), s.Align(s.Center), s.Justify(s.Center),
	).Role(ui.RoleImage).Label(name)
	if outline {
		box.Style(s.BorderWidth(1), s.BorderColor(kit.Border), s.Background(kit.SurfaceSecondary))
	}
	box.Children(func() { ui.Icon(svg).Style(s.Width(mark), s.Height(mark), s.TextColor(kit.Foreground)) })
	return box
}

// AgentIcons overlaps the marks of the usable agents among ids, three at most
// and the number of the others.
func AgentIcons(a Agents, ids []string) {
	var shown, roster []string
	for _, x := range a.Info {
		roster = append(roster, x.ID)
	}
	for _, id := range ids {
		if a.Usable(id) && !slices.Contains(shown, id) {
			shown = append(shown, id)
		}
	}
	if len(shown) == 0 {
		return
	}
	shown = logic.SortAgents(shown, roster)
	ring := s.Shadow(s.BoxShadow{Spread: 1, Color: kit.Surface})
	ui.Row().Style(s.Align(s.Center), s.NoShrink(true)).Children(func() {
		for i, id := range shown[:min(3, len(shown))] {
			circle := ui.Box().Style(s.Radius(IconXS/2), s.Background(kit.Surface), ring, s.ZIndex(3-i)).Tooltip(a.Name(id))
			if i > 0 {
				circle.Style(s.MarginLeft(-kit.Space1))
			}
			circle.Children(func() { AgentIcon(id, a.Name(id), IconXS, false) })
		}
		if n := len(shown) - 3; n > 0 {
			ui.Box().Style(
				s.Width(IconXS), s.Height(IconXS), s.MarginLeft(-kit.Space1), s.Radius(IconXS/2), s.Background(kit.Default), ring,
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				kit.Line(fmt.Sprintf("+%d", n), 10, 15, kit.Muted).Style(s.FontWeight(s.Medium))
			})
		}
	})
}

// AgentSelectorOptions are what an AgentSelector shows besides the agents.
type AgentSelectorOptions struct {
	Label string
	// Empty, "" for "no agents available", and EmptyHelp stand in for the tags
	// when there are no agents.
	Empty, EmptyHelp string
	// MarkSelected puts a plus after each chosen name.
	MarkSelected bool
	// Secondary is for tags on a card.
	Secondary bool
	// Error says why the choice is not accepted.
	Error string
}

// AgentSelector chooses any number of agents from a group of tags.
//
// shortcut: an error shows under the tags without their red frame, which
// kit.TagGroup cannot draw; add it there when a form needs it.
func AgentSelector(t i18n.Table, agents []api.AgentInfo, selected *ui.Signal[[]string], o AgentSelectorOptions) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		if o.Label != "" {
			kit.Label(o.Label)
		}
		if len(agents) == 0 {
			empty := o.Empty
			if empty == "" {
				empty = t.T("noAgentsAvailable")
			}
			kit.Text(empty, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
			if o.EmptyHelp != "" {
				kit.Text(o.EmptyHelp, kit.TextXS, kit.LineXS, kit.Muted)
			}
			return
		}
		options := make([]kit.Option, len(agents))
		for i, a := range agents {
			options[i] = kit.Option{ID: a.ID, Label: a.DisplayName}
			if o.MarkSelected {
				options[i].Content = func() {
					kit.Line(a.DisplayName, kit.TextXS, kit.LineXS, kit.DefaultForeground).Style(s.FontWeight(s.Medium))
					ui.Show(func() bool { return slices.Contains(selected.Get(), a.ID) }, func() {
						kit.Icon("Plus", 12, kit.DefaultForeground)
					})
				}
			}
		}
		kit.TagGroup(o.Label, options, selected, true, !o.Secondary)
		if o.Error != "" {
			kit.ErrorText(o.Error)
		}
	})
}

// ScopeControl chooses between the global scope and one of the projects. grow
// is its share of the row. onChange gets "global" or "project" and the path.
func ScopeControl(t i18n.Table, projects []logic.Project, scope logic.PageScope, grow float32, onChange func(scope, path string)) {
	global := t.T("scopeSwitchGlobal")
	value, chosen := global, ""
	if scope.Scope == "project" {
		value = t.T("scopeSwitchProject")
		if scope.ProjectPath != nil {
			chosen = *scope.ProjectPath
			if i := slices.IndexFunc(projects, func(p logic.Project) bool { return p.Path == chosen }); i >= 0 {
				value = projects[i].Name
			}
		}
	}
	kit.Select("", value, t.T("scope"), grow, func(menu *ui.Menu) {
		menu.Item(global).Checked(scope.Scope != "project").OnClick(func() { onChange("global", "") })
		for _, p := range projects {
			menu.Item(p.Name).Checked(p.Path == chosen).OnClick(func() { onChange("project", p.Path) })
		}
	})
}

// ProjectSelector chooses a project by id, "" for none yet.
func ProjectSelector(t i18n.Table, projects []logic.Project, selected *ui.Signal[string]) ui.Element {
	const none = "empty"
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	if len(ids) == 0 {
		ids = []string{none}
	}
	return kit.SelectBox(selected, ids, kit.SelectOptions{
		Secondary: true, NoMark: true, Placeholder: t.T("selectProject"),
		Name: func(id string) string {
			if i := slices.IndexFunc(projects, func(p logic.Project) bool { return p.ID == id }); i >= 0 {
				return projects[i].Name
			}
			return t.T("noProjects")
		},
		Disabled: func(id string) bool { return id == none && len(projects) == 0 },
	})
}

// ResultStatus is one line of an operation over several targets; status is
// "pending", "success" or "error", whose reason replaces statusText.
func ResultStatus(name, status, statusText, reason string) {
	ui.Row().Style(s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Start), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary)).Children(func() {
		top := s.MarginTop(kit.Space0_5)
		switch status {
		case "pending":
			kit.Spin(kit.Icon("ArrowPath", 16, kit.Muted).Style(top), time.Second)
		case "success":
			kit.Icon("CheckCircle", 16, kit.Success).Style(top)
		case "error":
			kit.Icon("XCircle", 16, kit.Danger).Style(top)
		}
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
			kit.Text(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			if reason != "" {
				kit.Text(reason, kit.TextXS, kit.LineXS, kit.Muted).Role(ui.RoleAlert).Label(reason)
				return
			}
			kit.Text(statusText, kit.TextXS, kit.LineXS, kit.Muted)
		})
	})
}

// Selection is what is checked in a list (use-multi-select.ts).
type Selection struct {
	keys  *ui.Signal[[]string]
	multi logic.MultiSelect
}

// NewSelection returns an empty selection.
func NewSelection() *Selection {
	return &Selection{keys: ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])}
}

// Keys are the checked ones, followed by what reads them.
func (l *Selection) Keys() []string { return l.keys.Get() }

// Has reports that key is checked.
func (l *Selection) Has(key string) bool { return slices.Contains(l.keys.Get(), key) }

// Set checks exactly keys.
func (l *Selection) Set(keys ...string) { l.keys.Set(keys) }

// Click applies a click on key, with the modifiers held, to a list showing
// ordered. toggle is the multi-select mode; grouped keeps what is checked in
// the other groups of the list.
func (l *Selection) Click(key string, ordered []string, mods ui.Modifiers, toggle, grouped bool) {
	before := l.keys.Peek()
	reported := before
	if grouped {
		reported = slices.DeleteFunc(slices.Clone(before), func(k string) bool { return !slices.Contains(ordered, k) })
	}
	l.multi.Always = toggle
	next, _ := l.multi.Click(before, logic.ToggleSelection(reported, key), ordered, mods&ui.Shift != 0, mods&(ui.Super|ui.Ctrl) != 0, grouped)
	l.keys.Set(next)
}

// FloatingBar offers the actions on a selection over the bottom of its parent,
// while count returns more than 0. A nil action has no button.
func FloatingBar(t i18n.Table, count, total func() int, manageAgents, manageTags, remove func()) {
	ui.Show(func() bool { return count() > 0 }, func() {
		kit.FloatingBar(func() string { return fmt.Sprintf("%d/%d", count(), total()) }, func() {
			button := func(v kit.Variant, icon, label string, click func()) {
				if click != nil {
					kit.SpacedButton(v, kit.ButtonSm, kit.Space1_5, icon, label, click)
				}
			}
			button(kit.Secondary, "UserGroup", t.T("manageAgents"), manageAgents)
			button(kit.Secondary, "Tag", t.T("manageTags"), manageTags)
			button(kit.Destructive, "Trash", t.T("deleteSelected"), remove)
		})
	})
}
