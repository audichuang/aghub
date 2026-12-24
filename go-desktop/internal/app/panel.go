package app

import (
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

func compareNames(a, b string) int { return collate.New(language.Und).CompareString(a, b) }

func (m *Model) active() (group, bool) {
	return activeGroup(m.groups, m.selected.Get(), m.agent.Get())
}

// activePath identifies the skill the panel shows, "" for none.
func (m *Model) activePath() string {
	m.version.Get()
	g, ok := m.active()
	if !ok {
		return ""
	}
	return g.Items[0].SourcePath
}

// panel is the right-hand side: the detail of the active skill, or the empty
// state.
func (m *Model) panel() {
	ui.Dynamic(func() {
		m.version.Get()
		g, ok := m.active()
		if !ok {
			m.emptyPanel()
			return
		}
		if !matchesSearch(g, m.query.Get()) {
			m.outsideSearch()
		}
		m.detail(g)
	})
}

func (m *Model) emptyPanel() {
	kit.Centered().Children(func() {
		kit.Text(m.t.T("skillsEmptyStateHint"), kit.TextSm, kit.LineSm, kit.Muted)
		ui.Row().Style(s.Gap(8)).Children(func() {
			// The market and the import panel are not ported.
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("discoverSkills"), nil)
			kit.Button(kit.Secondary, kit.ButtonMd, "", m.t.T("importFromFile"), nil)
		})
	})
}

func (m *Model) outsideSearch() {
	ui.Column().Style(
		s.Padding(12), s.Align(s.Stretch), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
	).Children(func() {
		ui.Row().Role(ui.RoleStatus).Style(
			s.Background(kit.Surface), s.Radius(kit.RadiusCard), s.Shadow(kit.SurfaceShadow),
			s.Padding(12, 20), s.Gap(20), s.Align(s.Start),
		).Children(func() {
			kit.Icon("Info", 16, kit.AccentSoftForeground).Style(s.MarginTop(4), s.AlignSelf(s.Start))
			ui.Column().Style(s.Gap(8), s.Align(s.Start)).Children(func() {
				kit.Text(m.t.T("skillOutsideSearchResults"), kit.TextSm, kit.LineSm, kit.Muted)
				kit.Button(kit.Secondary, kit.ButtonSm, "", m.t.T("clearSearch"), func() { m.query.Set("") })
			})
		})
	})
}

func (m *Model) detail(g group) {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(24), s.Gap(16), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			m.detailCard(g)
			if m.content != "" {
				m.accordion(m.t.T("skillContent"), "", m.showContent, func() {
					ui.Box().Style(s.Padding(12), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary)).Children(func() {
						ui.Text(m.content).Style(s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS)).Selectable()
					})
				})
			}
			if m.tree != nil && supplementary(*m.tree) {
				m.accordion(m.t.T("skillFiles"), m.t.T("skillFilesDescription", "count", countNodes(*m.tree)), m.showFiles, func() {
					m.treeRows(*m.tree, 1)
				})
			}
		})
	})
}

func (m *Model) detailCard(g group) {
	skill := g.Items[0]
	kit.Card().Style(s.Padding(16), s.Gap(12), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Align(s.Start)).Children(func() {
			kit.Text(g.Name, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Selectable()
			if skill.Description != "" {
				kit.Text(skill.Description, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(8)).Selectable()
			}
			m.usageLine(g.Name)
		})
		m.actions(g.Name)
		ui.Column().Style(s.Gap(24), s.Align(s.Stretch)).Children(func() {
			if len(skill.Tools) > 0 {
				section(fmt.Sprintf("%s (%d)", m.t.T("tools"), len(skill.Tools)), func() {
					ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
						for _, tool := range skill.Tools {
							kit.TextChip(kit.Default.Alpha(.5), tool)
						}
					})
				})
			}
			m.locationSection(g)
			m.sourceSection(g)
			ui.Row().Style(
				s.PaddingTop(16), s.Gap(12), s.Wrap(true),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
			).Children(func() {
				// Both open dialogs that are not ported.
				kit.Button(kit.Secondary, kit.ButtonMd, "Plus", m.t.T("transfer"), nil)
				kit.Button(kit.Primary, kit.ButtonMd, "Cog6Tooth", m.t.T("manageAgents"), nil)
			})
		})
	})
}

func (m *Model) usageLine(name string) {
	i := slices.IndexFunc(m.usage, func(u api.Usage) bool { return u.Name == name })
	if i < 0 {
		return
	}
	u := m.usage[i]
	ui.Row().Style(s.MarginTop(8), s.Gap(8), s.Align(s.Center)).Children(func() {
		if u.UsageCount == 0 {
			kit.TextChip(kit.Warning.Alpha(.15), m.t.T("skillUsageNever"))
		} else {
			kit.TextChip(kit.Default.Alpha(.5), m.t.T("skillUsageUsed", "count", u.UsageCount))
		}
		if u.LastUsedAt != 0 {
			// As toLocaleDateString: the system's locale, not the app's language.
			day := i18n.FormatDate(ui.Current().Locale(), time.UnixMilli(u.LastUsedAt), i18n.DateOptions{})
			kit.Line(day, kit.TextXS, kit.LineXS, kit.Muted)
		}
	})
}

func (m *Model) actions(name string) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		// Searching skills.sh, tags and delete are not ported.
		kit.IconButton("MagnifyingGlass", 20, 44, kit.Muted, m.t.T("searchOnSkillsSh"), nil)
		star, color, label := "StarOutline", kit.Muted, m.t.T("starSkill")
		if m.starred[name] {
			star, color, label = "Star", kit.Warning, m.t.T("unstarSkill")
		}
		kit.IconButton(star, 20, 44, color, label, func() {
			m.starred[name] = !m.starred[name]
			m.changed()
		})
		kit.IconButton("Tag", 20, 44, kit.Muted, m.t.T("manageTags"), nil)
		kit.IconButton("Trash", 16, 44, kit.Muted, m.t.T("deleteSkill"), nil)
	})
}

// section is a titled block of the card.
func section(title string, body func()) {
	ui.Column().Style(s.Gap(12), s.Align(s.Stretch)).Children(func() {
		ui.Text(strings.ToUpper(title)).Role(ui.RoleHeading).Level(3).Style(
			s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.FontWeight(s.Medium),
			s.TextColor(kit.Muted), s.LetterSpacing(0.6),
		)
		body()
	})
}

type location struct {
	path, canonical string
	agents          []string // ids, in the order of the agents list
}

// locations groups the rows of a skill by the directory they were read from.
func locations(items []api.Skill, agents []api.Agent) []location {
	order := func(id string) int {
		return slices.IndexFunc(agents, func(a api.Agent) bool { return a.ID == id })
	}
	at := map[string]int{}
	var out []location
	for _, it := range items {
		if it.SourcePath == "" || it.Agent == "" || it.Source == "" {
			continue
		}
		i, ok := at[it.SourcePath]
		if !ok {
			i = len(out)
			at[it.SourcePath] = i
			out = append(out, location{path: it.SourcePath, canonical: it.CanonicalPath})
		}
		if !slices.Contains(out[i].agents, it.Agent) {
			out[i].agents = append(out[i].agents, it.Agent)
		}
	}
	for _, l := range out {
		slices.SortStableFunc(l.agents, func(a, b string) int { return order(a) - order(b) })
	}
	slices.SortFunc(out, func(a, b location) int { return compareNames(a.path, b.path) })
	return out
}

func (m *Model) locationSection(g group) {
	all := locations(g.Items, m.agents)
	if len(all) == 0 {
		return
	}
	shown := all
	if !m.allLocations && len(all) > 3 {
		shown = all[:2]
	}
	section(fmt.Sprintf("%s (%d)", m.t.T("locations"), len(all)), func() {
		ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
			for _, l := range shown {
				m.locationRow(l)
			}
			if len(all) > 3 {
				icon, label := "ChevronDown", m.t.T("showMore", "count", len(all)-2)
				if m.allLocations {
					icon, label = "ChevronUp", m.t.T("showLess")
				}
				ui.ButtonBase().Style(s.Gap(4), s.Align(s.Center), s.Justify(s.Start), s.MarginTop(8)).Label(label).
					OnClick(func() {
						m.allLocations = !m.allLocations
						m.changed()
					}).Children(func() {
					kit.Icon(icon, 14, kit.Muted)
					kit.Line(label, kit.TextXS, kit.LineXS, kit.Muted)
				})
			}
		})
	})
}

func (m *Model) locationRow(l location) {
	names := make([]string, len(l.agents))
	for i, id := range l.agents {
		names[i] = m.agentName(id)
	}
	box().Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				kit.Text(path.Dir(l.path), kit.TextXS, kit.LineXS, kit.Foreground).
					Style(s.Font("monospace"), s.Shrink(1)).Tooltip(l.path)
				if l.canonical != "" {
					kit.IconButton("Link", 12, 24, kit.Muted, m.t.T("symlink"), nil).Tooltip(m.t.T("symlink") + "\n" + path.Dir(l.canonical))
				}
			})
			kit.Text(strings.Join(names, ", "), 11, 16.5, kit.Muted).Style(s.MarginTop(2))
		})
		ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
			kit.IconButton("Trash", 16, 32, kit.Muted, m.t.T("delete"), nil)
			kit.IconButton("CodeBracket", 16, 32, kit.Muted, m.t.T("editInEditor"), func() {
				m.send("integrations/open-with-editor", map[string]string{"path": l.path})
			})
			kit.IconButton("Folder", 16, 32, kit.Muted, m.t.T("openFolder"), func() {
				m.send("integrations/open-folder", map[string]string{"path": l.path})
			})
		})
	})
}

// box is the filled row of the location and source blocks.
func box() ui.Element {
	return ui.Row().Style(
		s.Align(s.Center), s.Gap(12), s.Padding(8, 12), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary),
	)
}

func (m *Model) sourceSection(g group) {
	i := slices.IndexFunc(m.lock, func(e api.LockEntry) bool { return e.Name == g.Name })
	if i < 0 {
		return
	}
	entry := m.lock[i]
	hash := entry.ContentHash
	if hash == "" {
		hash = entry.SkillFolderHash
	}
	var update api.Update
	if j := slices.IndexFunc(m.updates, func(u api.Update) bool { return u.Name == g.Name }); j >= 0 {
		update = m.updates[j]
	}
	section(m.t.T("installedFrom"), func() {
		box().Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					icon := "GlobeAlt"
					if strings.EqualFold(entry.SourceType, "github") {
						icon = "GitHub"
					}
					kit.Icon(icon, 14, kit.Muted)
					kit.Line(entry.Source, kit.TextSm, kit.LineSm, kit.Foreground)
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						kit.Icon("Hashtag", 12, kit.Muted)
						kit.Line(hash[:min(8, len(hash))], kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
					})
					if entry.SourceURL == "" {
						return
					}
					m.badge(update.Status, update.Reason)
					if update.Status == "updateAvailable" {
						// Applying mutates the skill: not ported.
						kit.Button(kit.Secondary, kit.ButtonXS, "ArrowPath", m.t.T("apply"), nil)
					}
				})
			})
			ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
				if !strings.EqualFold(entry.SourceType, "local") {
					kit.IconButton("GlobeAlt", 16, 32, kit.Muted, m.t.T("viewSkillSource"), nil)
				}
				if entry.SourceURL != "" {
					kit.IconButton("ArrowPath", 16, 32, kit.Muted, m.t.T("syncFromSource"), nil)
					c := ui.Current()
					kit.IconButton("Link", 16, 32, kit.Muted, m.t.T("openInBrowser"), func() { c.OpenURL(entry.SourceURL) })
				}
			})
		})
	})
}

func (m *Model) accordion(title, subtitle string, open *ui.Signal[bool], body func()) {
	kit.Card().Style(s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
		head := ui.ButtonBase().Style(
			s.Padding(16), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
		).Label(title).OnClick(func() { open.Set(!open.Peek()) })
		head.Children(func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Start)).Children(func() {
				kit.Line(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
				if subtitle != "" {
					kit.Line(subtitle, kit.TextXS, kit.LineXS, kit.Muted)
				}
			})
			ui.DynamicOn(open.Get, func(open bool) {
				if open {
					kit.Icon("ChevronUp", 16, kit.Muted)
				} else {
					kit.Icon("ChevronDown", 16, kit.Muted)
				}
			})
		})
		ui.DynamicOn(open.Get, func(open bool) {
			if open {
				ui.Column().Style(s.Padding(0, 16, 16, 16), s.Align(s.Stretch)).Children(body)
			}
		})
	})
}

func supplementary(n api.TreeNode) bool {
	return slices.ContainsFunc(n.Children, func(c api.TreeNode) bool {
		return c.Name != "SKILL.md" || supplementary(c)
	})
}

func countNodes(n api.TreeNode) int {
	total := len(n.Children)
	for _, c := range n.Children {
		total += countNodes(c)
	}
	return total
}

func (m *Model) treeRows(n api.TreeNode, depth int) {
	for _, child := range n.Children {
		ui.Row().Style(s.Padding(6, 8), s.PaddingLeft(float32(depth)*16+8), s.Gap(8), s.Align(s.Center)).Children(func() {
			if child.Kind == "directory" {
				kit.Icon("Folder", 16, kit.Accent)
			} else {
				kit.Icon("Document", 16, kit.Muted)
			}
			kit.Line(child.Name, kit.TextSm, kit.LineSm, kit.Foreground)
		}).Tooltip(child.Path)
		m.treeRows(child, depth+1)
	}
}

// cost estimates what one agent's listing costs at every turn, as
// src/lib/skill-context-cost.ts does. It is for the picked agent, or the only
// one with skills.
type cost struct {
	agent                          string
	chars, tokens, budget, demoted int
}

const (
	maxDescriptionChars = 1536
	listingBudget       = 8000 // 1% of a 200k window, at 4 bytes a token
)

func (m *Model) cost(rows []agentCount, selected string) (cost, bool) {
	agent := selected
	if agent == "" && len(rows) == 1 {
		agent = rows[0].id
	}
	if agent == "" {
		return cost{}, false
	}
	var skills []api.Skill
	for _, sk := range m.skills {
		if sk.Agent == agent {
			skills = append(skills, sk)
		}
	}
	c := estimate(skills)
	c.agent = agent
	return c, c.chars > 0
}

// estimate counts each name once. Lengths are JavaScript's: UTF-16 units.
func estimate(skills []api.Skill) cost {
	seen := map[string]bool{}
	var lines []string
	var savings []int
	chars := 0
	for _, sk := range skills {
		if seen[sk.Name] {
			continue
		}
		seen[sk.Name] = true
		desc := utf16.Encode([]rune(sk.Description))
		desc = desc[:min(len(desc), maxDescriptionChars)]
		name := len(utf16.Encode([]rune(sk.Name)))
		chars += name + 4 + len(desc)
		savings = append(savings, len(desc)+2)
		lines = append(lines, "- "+sk.Name+": "+string(utf16.Decode(desc)))
	}
	if len(lines) == 0 {
		return cost{}
	}
	c := cost{chars: chars + len(lines) - 1, budget: listingBudget}
	c.tokens = estimateTokens(strings.Join(lines, "\n"))
	slices.SortFunc(savings, func(a, b int) int { return b - a })
	for freed := 0; c.demoted < len(savings) && freed < c.chars-c.budget; c.demoted++ {
		freed += savings[c.demoted]
	}
	return c
}

// estimateTokens buckets CJK apart: Han characters run about a token each.
func estimateTokens(text string) int {
	cjk, all := 0, 0
	for _, r := range text {
		all++
		switch {
		case r >= 0x3000 && r <= 0x30FF, r >= 0x3400 && r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF,
			r >= 0xF900 && r <= 0xFAFF, r >= 0xFF00 && r <= 0xFFEF:
			cjk++
		}
	}
	return int(math.Ceil(float64(cjk)/1.03 + float64(all-cjk)/4.75))
}

func (m *Model) costLine(c cost) {
	num := message.NewPrinter(language.English)
	f := func(n int) string { return num.Sprint(n) }
	key, tip := "skillContextCostNoBudget", "skillContextCostTooltipNoBudget"
	color := kit.Muted
	over := ""
	// Only Claude Code's budget arithmetic is known.
	if c.agent == "claude" {
		key, tip = "skillContextCost", "skillContextCostTooltip"
		if c.demoted > 0 {
			color = kit.Warning
			over = " · " + m.t.T("skillContextOverBudget", "count", c.demoted)
		}
	}
	line := m.t.T(key, "tokens", f(c.tokens), "chars", f(c.chars), "budget", f(c.budget))
	kit.Text(line+over, kit.TextXS, kit.LineXS, color).Tooltip(m.t.T(tip))
}
