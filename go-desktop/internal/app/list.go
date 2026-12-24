package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

func (m *Model) skillsPage() {
	ui.DynamicOn(func() bool { m.version.Get(); return m.fatal() != nil }, func(failed bool) {
		if failed {
			m.loadFailed()
			return
		}
		m.skillsColumns()
	})
}

// loadFailed stands for the whole page: an empty list beside an update banner
// would read as "no skills installed".
func (m *Model) loadFailed() {
	kit.Centered().Style(s.PaddingX(kit.Space6)).Children(func() {
		ui.Dynamic(func() {
			m.version.Get()
			if err := m.fatal(); err != nil {
				errorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), reason(err), func() {
					kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), m.load)
				})
			}
		})
	})
}

func (m *Model) skillsColumns() {
	ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		m.listColumn()
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(m.panel)
	})
}

func (m *Model) listColumn() {
	ui.Column().Style(
		s.Width(320), s.NoShrink(true), s.Align(s.Stretch),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(kit.Border),
	).Children(func() {
		ui.Column().Style(s.PaddingX(kit.Space3), s.PaddingTop(kit.Space3), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(m.filters)
		})
		m.searchHeader()
		ui.Dynamic(m.statusStrip)
		m.skillList()
	})
}

type agentCount struct {
	id, name string
	count    int
}

// agentCounts is the agent filter's rows: distinct skills per usable agent,
// most first. The selected agent stays even with none left.
func (m *Model) agentCounts(selected string) (rows []agentCount, total int) {
	names := map[string]map[string]bool{}
	all := map[string]bool{}
	for _, sk := range m.skills {
		if !m.usable[sk.Agent] {
			continue
		}
		if names[sk.Agent] == nil {
			names[sk.Agent] = map[string]bool{}
		}
		names[sk.Agent][sk.Name] = true
		all[sk.Name] = true
	}
	if selected != "" && names[selected] == nil {
		names[selected] = map[string]bool{}
	}
	for id, set := range names {
		rows = append(rows, agentCount{id, m.agentName(id), len(set)})
	}
	slices.SortFunc(rows, func(a, b agentCount) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return compareNames(a.name, b.name)
	})
	return rows, len(all)
}

func (m *Model) agentName(id string) string {
	for _, a := range m.agents {
		if a.ID == id {
			return a.DisplayName
		}
	}
	return id
}

// filters is the scope select, the agent select and the cost of the listing.
func (m *Model) filters() {
	m.version.Get()
	selected := m.agent.Get()
	rows, total := m.agentCounts(selected)
	showSelect := len(rows) >= 2 || selected != ""
	ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
		scope := m.t.T("scopeSwitchGlobal")
		// Project scopes come from the React app's own store: not ported.
		kit.Select("", scope, m.t.T("scope"), 42, func(menu *ui.Menu) {
			menu.Item(scope).Checked(true)
		})
		if !showSelect {
			return
		}
		all := fmt.Sprintf("%s (%d)", m.t.T("allAgentsFilter"), total)
		value := all
		for _, r := range rows {
			if r.id == selected {
				value = fmt.Sprintf("%s (%d)", r.name, r.count)
			}
		}
		kit.Select("CpuChip", value, m.t.T("filterByAgent"), 58, func(menu *ui.Menu) {
			menu.Item(all).Checked(selected == "").OnClick(func() { m.agent.Set("") })
			for _, r := range rows {
				menu.Item(fmt.Sprintf("%s (%d)", r.name, r.count)).Checked(selected == r.id).
					OnClick(func() { m.agent.Set(r.id) })
			}
		})
	})
	if cost, ok := m.cost(rows, selected); ok {
		ui.Box().Style(s.PaddingTop(kit.Space1_5)).Children(func() { m.costLine(cost) })
	}
}

func (m *Model) searchHeader() {
	ui.Row().Style(s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		kit.SearchField(m.query, m.t.T("searchSkills"))
		ui.Row().Style(s.Gap(kit.Space1)).Children(func() {
			// Multi-select and the add menu lead to dialogs and panels that
			// are not ported yet.
			kit.IconButton("RectangleStack", 16, 32, kit.Muted, m.t.T("multiSelect"), nil)
			kit.IconButton("Plus", 16, 32, kit.DefaultForeground, m.t.T("addSkill"), nil)
			ui.Dynamic(func() {
				m.version.Get()
				busy := m.loadingSkills || m.checking
				b := kit.IconButton("ArrowPath", 16, 32, kit.DefaultForeground, m.t.T("refreshSkills"), m.refresh)
				if busy {
					// The React icon's animate-spin. The button is round, so
					// turning all of it looks the same.
					kit.Spin(b.Disabled(true), time.Second)
				}
			})
		})
	})
}

// statusStrip says what of the list could not be read, and what has updates.
func (m *Model) statusStrip() {
	m.version.Get()
	retry := func() { kit.Button(kit.Ghost, kit.ButtonSm, "", m.t.T("retry"), m.refresh) }
	// The last answer stays on screen when reading it again fails.
	if err := cmp.Or(m.skillsErr, m.lockErr); err != nil {
		strip("ExclamationTriangle", kit.Danger, m.t.T("errorBoundaryTitle"), reason(err), retry)
	}
	if m.updateErr != nil {
		strip("ExclamationTriangle", kit.Danger, m.t.T("skillUpdateCheckError"), reason(m.updateErr), retry)
	}
	if n := pendingUpdates(m.updates, m.lock); n > 0 {
		strip("ArrowPath", kit.Warning, m.t.T("updateAllSkills", "count", n), "", func() {
			// Applying updates mutates skills: not ported.
			kit.Button(kit.Ghost, kit.ButtonSm, "", m.t.T("sourceUpdateAll"), nil)
		})
	}
}

// strip is one notice above the list, with an optional line of detail.
func strip(icon string, color s.Color, text, detail string, action func()) {
	ui.Row().Role(ui.RoleStatus).Style(
		s.MarginX(kit.Space3), s.MarginBottom(kit.Space2), s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true),
		s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.BorderWidth(1), s.BorderColor(kit.Separator),
	).Children(func() {
		kit.Icon(icon, 16, color)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0))).Children(func() {
			kit.Line(text, kit.TextXS, kit.LineXS, kit.Foreground)
			if detail != "" {
				// Wrapped, not cut: the status is at the end of the reason. A
				// query string is one word too wide for the column, which
				// would push the button out, so it may break after each "&".
				kit.Text(strings.ReplaceAll(detail, "&", "&\u200b"), kit.TextXS, kit.LineXS, kit.Muted)
			}
		})
		action()
	})
}

type rowKind int

const (
	headerRow rowKind = iota
	skillRow
	footerRow
)

// listRow is one row of the virtualised list. It is comparable, so a row is
// made anew only when what it shows changes.
type listRow struct {
	kind    rowKind
	group   string // the source; "" for the unrecorded ones
	name    string // the skill
	count   int    // skills of a group, or agents of a skill
	open    bool
	last    bool
	update  string // the skill's update status worth a badge
	reason  string // why it cannot be checked, per row or for the whole group
	starred bool
}

func (r listRow) key() string { return fmt.Sprintf("%d\x00%s\x00%s", r.kind, r.group, r.name) }

// sharedReason is the one reason every skill of a group cannot be checked for,
// which the header then says once.
func sharedReason(skills []group, updates map[string]api.Update) string {
	reason := ""
	for i, g := range skills {
		u := updates[g.Name]
		if u.Status != "uncheckable" || i > 0 && u.Reason != reason {
			return ""
		}
		reason = u.Reason
	}
	return reason
}

// rows flattens the grouped list.
func (m *Model) rows() []listRow {
	m.version.Get()
	agent := m.agent.Get()
	updates := map[string]api.Update{}
	for _, u := range m.updates {
		updates[u.Name] = u
	}
	var out []listRow
	for _, g := range bySource(m.groups, m.lock, m.query.Get(), agent, m.starred) {
		open := !m.collapsed[g.Source]
		shared := sharedReason(g.Skills, updates)
		out = append(out, listRow{kind: headerRow, group: g.Source, count: len(g.Skills), open: open, reason: shared})
		if !open {
			continue
		}
		for i, sk := range g.Skills {
			r := listRow{kind: skillRow, group: g.Source, name: sk.Name, last: i == len(g.Skills)-1, starred: m.starred[sk.Name]}
			if agent == "" {
				r.count = len(sk.Items)
			}
			if u := updates[sk.Name]; shared == "" && u.Status != "upToDate" {
				r.update, r.reason = u.Status, u.Reason
			}
			out = append(out, r)
		}
		out = append(out, listRow{kind: footerRow, group: g.Source})
	}
	return out
}

func (m *Model) skillList() {
	// Until both arrive the list has nothing to say about what is installed.
	ui.DynamicOn(func() bool { m.version.Get(); return m.loadingLock || m.skills == nil }, func(loading bool) {
		if loading {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
			return
		}
		list := ui.List(m.rows, listRow.key, func(r listRow, _ ui.ListRow) { m.row(r) })
		list.Label(m.t.T("skills")).Style(s.Grow(1), s.Basis(s.Px(0)))
		list.OnKey(func(e ui.KeyEvent) bool {
			switch e.Key {
			case ui.KeyDown:
				m.step(1)
			case ui.KeyUp:
				m.step(-1)
			default:
				return false
			}
			return true
		})
		// An element of a list shows only while the list has no rows.
		list.Children(func() {
			kit.Text(m.t.T("noSkillsMatch"), kit.TextSm, kit.LineSm, kit.Muted).
				Style(s.Padding(kit.Space6, kit.Space3), s.TextAlign(s.Center), s.Width(s.Fill))
		})
	})
}

// step moves the selection to the next or previous skill of the list.
func (m *Model) step(by int) {
	var names []string
	for _, r := range m.rows() {
		if r.kind == skillRow {
			names = append(names, r.name)
		}
	}
	g, _ := m.active()
	i := slices.Index(names, g.Name) + by
	if i >= 0 && i < len(names) {
		m.selected.Set(names[i])
	}
}

func (m *Model) row(r listRow) {
	switch r.kind {
	case headerRow:
		m.groupHeader(r)
	case footerRow:
		ui.Box().Style(s.Width(s.Fill), s.Height(9), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Separator))
	case skillRow:
		m.skillItem(r)
	}
}

func (m *Model) groupHeader(r listRow) {
	title := r.group
	if title == "" {
		title = m.t.T("skillsUnrecordedSource")
	}
	// A header without the source's 32px buttons is as tall as its chevron.
	bar := float32(48)
	if r.group == "" {
		bar = 40
	}
	height, bottom := bar+9, float32(0)
	if !r.open {
		height, bottom = bar+2, 1
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Height(height), s.Align(s.Stretch),
		s.BorderWidth(1, 0, bottom, 0), s.BorderColor(kit.Separator),
	).Children(func() {
		ui.Row().Style(s.Height(bar), s.PaddingX(kit.Space3), s.Gap(kit.Space1), s.Align(s.Center), s.Hover(s.Background(kit.Default))).Children(func() {
			icon, label := "ChevronRight", m.t.T("expandSourceGroup")
			if r.open {
				icon, label = "ChevronDown", m.t.T("collapseSourceGroup")
			}
			kit.IconButton(icon, 16, 24, kit.Muted, label, func() {
				m.collapsed[r.group] = !m.collapsed[r.group]
				m.changed()
			}).Style(s.Radius(kit.RadiusSm))
			ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.Gap(kit.Space2), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
				kit.Line(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1))
				kit.Chip(kit.Default, 20).Children(func() {
					kit.Line(fmt.Sprint(r.count), kit.TextXS, kit.LineSm, kit.DefaultForeground).Style(s.FontWeight(s.Medium), s.PaddingX(kit.Space0_5))
				})
			})
			switch r.reason {
			case "":
			case "auth":
				kit.Button(kit.Ghost, kit.ButtonSm, "", m.t.T("credentialBind"), nil)
			default:
				kit.Line(m.t.T("skillGroupAllUncheckable"), kit.TextXS, kit.LineXS, kit.Muted).Tooltip(m.t.T(uncheckableKey(r.reason)))
			}
			if r.group != "" {
				// The source view and the group's agent dialog are not ported.
				kit.IconButton("ArrowTopRightOnSquare", 16, 32, kit.Muted, m.t.T("viewSkillSource"), nil)
				kit.IconButton("Users", 16, 32, kit.Muted, m.t.T("bulkManageGroupAgents"), nil)
			}
		})
	})
}

func (m *Model) skillItem(r listRow) {
	height := float32(40)
	if r.last {
		height = 36
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(height), s.PaddingLeft(kit.Space6), s.PaddingRight(kit.Space2), s.Align(s.Stretch)).Children(func() {
		current := func() bool {
			m.version.Get()
			g, ok := m.active()
			return ok && g.Name == r.name
		}
		item := ui.ButtonBase().Style(
			s.Height(36), s.PaddingX(kit.Space2), s.Gap(kit.Space2), s.Radius(kit.RadiusItem), s.Align(s.Center), s.Justify(s.Start),
			s.Hover(s.Background(kit.Default)), s.Cursor(s.CursorPointer),
			s.Checked(s.Background(kit.Surface), s.TextColor(kit.Foreground)),
		)
		item.Label(r.name).Selected(current).Style(s.TextColor(kit.Foreground)).OnClick(func() { m.selected.Set(r.name) })
		item.Children(func() {
			ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).Children(func() {
				if r.starred {
					kit.Icon("Star", 14, kit.Warning)
				}
			})
			kit.Line(r.name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
			m.badge(r.update, r.reason)
			if r.count > 0 {
				kit.Line(fmt.Sprint(r.count), kit.TextXS, kit.LineXS, kit.Muted).
					Tooltip(m.t.T("skillInstalledAgentCount", "count", r.count))
			}
		})
	})
}

func uncheckableKey(reason string) string {
	switch reason {
	case "auth":
		return "skillUncheckableAuth"
	case "network":
		return "skillUncheckableNetwork"
	case "local":
		return "skillUncheckableLocal"
	case "ssh", "unsupportedScheme":
		return "skillUncheckableUnsupported"
	case "noPath":
		return "skillUncheckableNoPath"
	case "notUpstream":
		return "skillUncheckableNotUpstream"
	case "timeout":
		return "skillUncheckableTimeout"
	case "ambiguousHost":
		return "skillUncheckableAmbiguousHost"
	}
	return "skillUncheckableGeneric"
}

// badge is SkillStatusBadge: only what the user can act on shows.
func (m *Model) badge(status, reason string) {
	var icon, label, tip string
	color := kit.Warning
	switch status {
	case "updateAvailable":
		icon, label = "ArrowPath", m.t.T("skillUpdateAvailableBadge")
	case "renamed":
		icon, label = "ExclamationTriangle", m.t.T("skillRenamedBadge")
	case "uncheckable":
		color = kit.Muted
		icon, label, tip = "QuestionMarkCircle", m.t.T("skillUncheckable"), m.t.T(uncheckableKey(reason))
		if reason == "auth" {
			icon, label, tip = "LockClosed", m.t.T("skillNeedsCredential"), m.t.T("skillNeedsCredentialTooltip")
		}
	default:
		return
	}
	bg := kit.Default.Alpha(.5)
	if status == "uncheckable" {
		bg = s.Transparent
	}
	chip := kit.Chip(bg, 16)
	if tip != "" {
		chip.Tooltip(tip)
	}
	chip.Children(func() {
		kit.Icon(icon, 12, color)
		kit.Line(label, kit.TextXS, kit.LineXS, color).Style(s.FontWeight(s.Medium))
	})
}
