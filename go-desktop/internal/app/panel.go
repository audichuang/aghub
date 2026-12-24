package app

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

func compareNames(a, b string) int { return collate.New(language.Und).CompareString(a, b) }

func (m *Model) active() (group, bool) {
	// The source view has no row of its own highlighted beneath it.
	if m.source != nil && m.source.Get() != "" {
		return group{}, false
	}
	return activeGroup(m.groups, m.selected.Get(), m.agent.Get())
}

// activePath identifies the skill the panel shows, "" for none.
func (m *Model) activePath() string {
	m.version.Get()
	g, ok := m.active()
	if !ok {
		return ""
	}
	return deref(g.Items[0].SourcePath)
}

// panel is the right-hand side: the detail of the active skill, or the empty
// state.
func (m *Model) panel() {
	ui.Dynamic(func() {
		m.version.Get()
		switch {
		case !m.scope.ready():
			kit.Centered().Children(func() { kit.Text(m.t.T("selectProject"), kit.TextSm, kit.LineSm, kit.Muted) })
			return
		case m.source.Get() != "":
			m.skillImportPanel("viewSkillSource")
			return
		case m.panelMode.Get() == "create":
			m.skillImportPanel("createCustomSkill")
			return
		case m.panelMode.Get() == "import":
			m.skillImportPanel("importFromFile")
			return
		case m.panelMode.Get() == "import-github":
			m.skillImportPanel("importRemoteSource")
			return
		}
		if m.skills == nil {
			kit.Centered().Children(func() { kit.Spinner(32) })
			return
		}
		g, ok := m.active()
		if !ok {
			m.emptyPanel()
			return
		}
		// A part of its own: a keystroke must not make the detail anew.
		ui.DynamicOn(func() bool { return !matchesSearch(g, m.query.Get()) }, func(outside bool) {
			if outside {
				m.outsideSearch()
			}
		})
		m.failedAction()
		m.detail(g)
	})
}

func (m *Model) emptyPanel() {
	kit.Centered().Children(func() {
		if len(m.groups) > 0 {
			// The agent filter left none to show.
			kit.Text(m.t.T("selectSkill"), kit.TextSm, kit.LineSm, kit.Muted)
			return
		}
		kit.Text(m.t.T("skillsEmptyStateHint"), kit.TextSm, kit.LineSm, kit.Muted)
		ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("menu.discoverSkills"), func() { m.env.Go("/skills-sh") })
			kit.Button(kit.Secondary, kit.ButtonMd, "", m.t.T("importFromFile"), func() { m.openPanel("import") })
		})
	})
}

func (m *Model) outsideSearch() {
	ui.Column().Style(
		s.Padding(kit.Space3), s.Align(s.Stretch), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
	).Children(func() {
		kit.Alert(m.t.T("skillOutsideSearchResults"), m.t.T("clearSearch"), func() { m.query.Set("") })
	})
}

// failedAction stays above the scrolled detail, where it is seen whichever row
// the action was on.
func (m *Model) failedAction() {
	f := m.actionErr
	if f == nil {
		return
	}
	ui.Box().Style(s.Padding(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		errorCard(m.t.T("connStatusError"), f.title, f.reason, func() {
			kit.IconButton("XMark", 16, 36, kit.Muted, m.t.T("menu.close"), func() {
				m.actionErr = nil
				m.changed()
			})
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), f.retry)
		})
	})
}

// readFailed stands where a part of the detail would, had it been read.
func (m *Model) readFailed(title string, err error) {
	errorCard(m.t.T("connStatusError"), title, reason(err), func() {
		kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), func() { m.loadDetail(m.detailPath) })
	})
}

func (m *Model) detail(g group) {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			m.detailCard(g)
			if m.contentErr != nil {
				m.readFailed(m.t.T("skillContent"), m.contentErr)
			} else if m.content != "" {
				kit.Accordion(m.t.T("skillContent"), "", m.showContent, func() {
					ui.Box().Style(s.Padding(kit.Space3), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary)).Children(func() {
						ui.Text(m.content).Style(s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS)).Selectable()
					})
				})
			}
			if m.treeErr != nil {
				m.readFailed(m.t.T("skillFiles"), m.treeErr)
			} else if m.tree != nil && logic.HasSupplementarySkillFiles(*m.tree) {
				kit.Accordion(m.t.T("skillFiles"), m.t.T("skillFilesDescription", "count", logic.CountTreeNodes(*m.tree)), m.showFiles, func() {
					if m.editor != "" {
						root := m.tree.Path
						kit.Button(kit.Ghost, kit.ButtonSm, "CodeBracket", m.t.T("editInEditor"), func() { m.openInEditor(root) }).
							Style(s.AlignSelf(s.Start), s.MarginBottom(kit.Space3))
					}
					m.treeRows(*m.tree, 1)
				})
			}
		})
	})
}

func (m *Model) detailCard(g group) {
	skill := g.Items[0]
	kit.Card().Style(s.Padding(kit.Space4), s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Align(s.Start)).Children(func() {
			kit.Text(g.Name, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Selectable()
			if d := deref(skill.Description); d != "" {
				kit.Text(d, kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
			}
			m.usageLine(g.Name)
		})
		m.actions(g)
		ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch)).Children(func() {
			if len(skill.Tools) > 0 {
				kit.Section(fmt.Sprintf("%s (%d)", m.t.T("tools"), len(skill.Tools)), func() {
					ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1_5)).Children(func() {
						for _, tool := range skill.Tools {
							kit.TextChip(kit.Default.Alpha(.5), tool)
						}
					})
				})
			}
			m.locationSection(g)
			m.sourceSection(g)
			ui.Row().Style(
				s.PaddingTop(kit.Space4), s.Gap(kit.Space3), s.Wrap(true),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator),
			).Children(func() {
				kit.Button(kit.Secondary, kit.ButtonMd, "Plus", m.t.T("transfer"), func() { m.dialogs.Transfer(g, m.scope.path) })
				kit.Button(kit.Primary, kit.ButtonMd, "Cog6Tooth", m.t.T("manageAgents"), func() {
					m.dialogs.ManageAgents(m.groupNamed(g.Name), m.scope.path)
				})
			})
		})
	})
}

func (m *Model) usageLine(name string) {
	i := slices.IndexFunc(m.usage, func(u api.SkillUsageResponse) bool { return u.Name == name })
	if i < 0 {
		return
	}
	u := m.usage[i]
	ui.Row().Style(s.MarginTop(kit.Space2), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
		if u.UsageCount == 0 {
			kit.TextChip(kit.Warning.Alpha(.15), m.t.T("skillUsageNever"))
		} else {
			kit.TextChip(kit.Default.Alpha(.5), m.t.T("skillUsageUsed", "count", u.UsageCount))
		}
		if u.LastUsedAt != nil && *u.LastUsedAt != 0 {
			// As toLocaleDateString: the system's locale, not the app's language.
			day := i18n.FormatDate(ui.Current().Locale(), time.UnixMilli(*u.LastUsedAt), i18n.DateOptions{})
			kit.Line(day, kit.TextXS, kit.LineXS, kit.Muted)
		}
	})
}

func (m *Model) actions(g group) {
	name := g.Name
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
		// As React, a name too short to search for leaves the button dead.
		query := strings.TrimSpace(name)
		search := kit.IconButton("MagnifyingGlass", 20, 44, kit.Muted, m.t.T("searchOnSkillsSh"), func() {
			m.env.Go("/skills-sh/search?" + url.Values{"q": {query}}.Encode())
		})
		if len([]rune(query)) < 2 {
			search.Disabled(true)
		}
		star, color, label := "StarOutline", kit.Muted, m.t.T("starSkill")
		if m.starred[name] {
			star, color, label = "Star", kit.Warning, m.t.T("unstarSkill")
		}
		kit.IconButton(star, 20, 44, color, label, func() { m.toggleStar(name) })
		kit.IconButton("Tag", 20, 44, kit.Muted, m.t.T("manageTags"), func() { m.dialogs.Tags([]string{name}) })
		kit.IconButton("Trash", 16, 44, kit.Muted, m.t.T("deleteSkill"), func() { m.dialogs.Delete(g, m.scope.path) })
	})
}

func (m *Model) locationSection(g group) {
	all := logic.BuildLocationGroups(g.Items, agentIDs(m.agents))
	if len(all) == 0 {
		return
	}
	shown := all
	if !m.allLocations && len(all) > 3 {
		shown = all[:2]
	}
	kit.Section(fmt.Sprintf("%s (%d)", m.t.T("locations"), len(all)), func() {
		ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
			for _, l := range shown {
				m.locationRow(g.Name, l)
			}
			if len(all) > 3 {
				icon, label := "ChevronDown", m.t.T("showMore", "count", len(all)-2)
				if m.allLocations {
					icon, label = "ChevronUp", m.t.T("showLess")
				}
				ui.ButtonBase().Style(s.Gap(kit.Space1), s.Align(s.Center), s.Justify(s.Start), s.MarginTop(kit.Space2)).Label(label).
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

func (m *Model) locationRow(skill string, l logic.LocationGroup) {
	var names []string
	for _, x := range l.Installations {
		names = append(names, m.agents.Name(x.Agent))
	}
	names = slices.Compact(names)
	canonical := deref(l.CanonicalPath)
	kit.Well().Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
				kit.Text(path.Dir(l.SourcePath), kit.TextXS, kit.LineXS, kit.Foreground).
					Style(s.Font("monospace"), s.Shrink(1)).Tooltip(l.SourcePath)
				if canonical != "" {
					kit.IconButton("Link", 12, 24, kit.Muted, m.t.T("symlink"), nil).Tooltip(m.t.T("symlink") + "\n" + path.Dir(canonical))
				}
			})
			kit.Text(strings.Join(names, ", "), 11, 16.5, kit.Muted).Style(s.MarginTop(kit.Space0_5))
		})
		ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
			kit.IconButton("Trash", 16, 32, kit.Muted, m.t.T("delete"), func() { m.dialogs.DeleteLocation(skill, l, m.scope.path) })
			// Without an installed editor React sends a request that can only fail.
			kit.IconButton("CodeBracket", 16, 32, kit.Muted, m.t.T("editInEditor"), func() { m.openInEditor(l.SourcePath) }).
				Disabled(m.editor == "")
			kit.IconButton("Folder", 16, 32, kit.Muted, m.t.T("openFolder"), func() {
				m.openFolder(l.SourcePath)
			})
		})
	})
}

func (m *Model) sourceSection(g group) {
	i := slices.IndexFunc(m.lock, func(e lockEntry) bool { return e.Name == g.Name })
	if i < 0 {
		return
	}
	entry := m.lock[i]
	hash, link, binding := entry.Hash, entry.sourceURL(), entry.bindingSource(m.scope.scope)
	scope := "global"
	if src := g.Items[0].Source; src != nil {
		scope = string(*src)
	}
	update, checked := m.updateOf(g.Name, scope)
	kit.Section(m.t.T("installedFrom"), func() {
		kit.Well().Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Start), s.Gap(kit.Space1)).Children(func() {
				ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
					icon := "GlobeAlt"
					if strings.EqualFold(entry.SourceType, "github") {
						icon = "GitHub"
					}
					kit.Icon(icon, 14, kit.Muted)
					kit.Line(entry.Source, kit.TextSm, kit.LineSm, kit.Foreground)
				})
				ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						kit.Icon("Hashtag", 12, kit.Muted)
						kit.Line(hash[:min(8, len(hash))], kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
					})
					if link == "" {
						return
					}
					if !checked {
						label := m.t.T("checkForSkillUpdates")
						if m.checking {
							label = m.t.T("checkingForSkillUpdates")
						}
						kit.Button(kit.Ghost, kit.ButtonXS, "", label, m.checkUpdates).Disabled(m.checking)
						return
					}
					var resolve func()
					if binding != "" {
						resolve = func() { m.dialogs.BindCredential(binding) }
					}
					m.updateBadge(update, resolve)
					if update.Status == "updateAvailable" {
						label := m.t.T("apply")
						if m.applying == g.Name {
							label = m.t.T("applying")
						}
						kit.Button(kit.Secondary, kit.ButtonXS, "ArrowPath", label, func() { m.applyUpdate(update) }).Disabled(m.applying != "")
					}
				})
			})
			ui.Row().Style(s.Gap(kit.Space1), s.NoShrink(true)).Children(func() {
				if entry.Source != "" && !strings.EqualFold(entry.SourceType, "local") {
					kit.IconButton("GlobeAlt", 16, 32, kit.Muted, m.t.T("viewSkillSource"), func() {
						m.showSource(logic.SourceCoordinate(entry.Source, entry.SourceURL))
					})
				}
				if link != "" {
					kit.IconButton("ArrowPath", 16, 32, kit.Muted, m.t.T("syncFromSource"), func() {
						m.dialogs.Sync(g, link, entry.SkillPath, m.scope.path)
					})
					c := ui.Current()
					kit.IconButton("Link", 16, 32, kit.Muted, m.t.T("openInBrowser"), func() { m.openURL(c, link) })
				}
			})
		})
	})
}

func (m *Model) openURL(c *ui.Context, link string) {
	m.actionErr = nil
	m.changed()
	shown := m.detailPath
	c.OpenURLThen(link, func(err error) {
		if err != nil && m.detailPath == shown {
			m.actionErr = &failure{m.t.T("openInBrowser"), err.Error(), func() { m.openURL(c, link) }}
			m.changed()
		}
	})
}

func (m *Model) treeRows(n api.SkillTreeNodeResponse, depth int) {
	for _, child := range n.Children {
		ui.Row().Style(s.Padding(kit.Space1_5, kit.Space2), s.PaddingLeft(float32(depth)*kit.Space4+kit.Space2), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			if child.Kind == api.SkillTreeNodeKindDirectory {
				kit.Icon("Folder", 16, kit.Accent)
			} else {
				kit.Icon("Document", 16, kit.Muted)
			}
			kit.Line(child.Name, kit.TextSm, kit.LineSm, kit.Foreground)
		}).Tooltip(child.Path)
		m.treeRows(child, depth+1)
	}
}

// listingCost is what one agent's listing costs at every turn.
type listingCost struct {
	logic.ContextCost
	agent string
}

// cost is for the picked agent, or the only one with skills.
func (m *Model) cost(rows []agentCount, selected string) (listingCost, bool) {
	agent := selected
	if agent == "" && len(rows) == 1 {
		agent = rows[0].id
	}
	if agent == "" {
		return listingCost{}, false
	}
	var skills []logic.CostInput
	for _, sk := range m.skills {
		if deref(sk.Agent) == agent {
			skills = append(skills, logic.CostInput{Name: sk.Name, Description: deref(sk.Description)})
		}
	}
	c := logic.EstimateSkillContextCost(skills, 0)
	return listingCost{c, agent}, c.TotalChars > 0
}

func (m *Model) costLine(c listingCost) {
	num := message.NewPrinter(language.English)
	f := func(n int) string { return num.Sprint(n) }
	key, tip := "skillContextCostNoBudget", "skillContextCostTooltipNoBudget"
	color := kit.Muted
	over := ""
	// Only Claude Code's budget arithmetic is known.
	if c.agent == "claude" {
		key, tip = "skillContextCost", "skillContextCostTooltip"
		if c.MinDemotedSkills > 0 {
			color = kit.Warning
			over = " · " + m.t.T("skillContextOverBudget", "count", c.MinDemotedSkills)
		}
	}
	line := m.t.T(key, "tokens", f(c.TotalTokens), "chars", f(c.TotalChars), "budget", f(c.BudgetChars))
	kit.Text(line+over, kit.TextXS, kit.LineXS, color).Tooltip(m.t.T(tip))
}
