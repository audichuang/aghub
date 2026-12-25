package app

import (
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	skillui "github.com/audichuang/aghub/go-desktop/internal/page/skills"
)

func compareNames(a, b string) int { return collate.New(language.Und).CompareString(a, b) }

func (m *Model) active() (group, bool) {
	// The source view has no row of its own highlighted beneath it.
	if m.source != nil && m.source.Get() != "" {
		return group{}, false
	}
	return activeGroup(m.groups, m.selected.Get(), m.agent.Get())
}

// panelKind is what the right-hand side holds; name is the detail's skill or
// the source view's coordinate.
type panelKind struct{ kind, name string }

func (m *Model) panelKey() panelKind {
	m.version.Get()
	switch {
	case !m.scope.ready():
		return panelKind{kind: "no-project"}
	case m.source.Get() != "" && m.importing:
		return panelKind{"source-import", m.source.Get()}
	case m.source.Get() != "":
		return panelKind{"source", m.source.Get()}
	case m.panelMode.Get() != "":
		return panelKind{kind: m.panelMode.Get()}
	case m.skills == nil:
		return panelKind{kind: "loading"}
	}
	if g, ok := m.active(); ok {
		return panelKind{"skill", g.Name}
	}
	return panelKind{kind: "empty"}
}

// panel is the right-hand side. Each kind is its own branch, so that what one
// holds, as a half-filled form, stays while the page's data changes.
func (m *Model) panel() {
	kit.DynamicOn(m.panelKey, func(k panelKind) {
		done := func() {
			m.panelMode.Set("")
			m.changed()
		}
		switch k.kind {
		case "no-project":
			kit.Centered().Children(func() { kit.Text(m.t.T("selectProject"), kit.TextSm, kit.LineSm, kit.Muted) })
		case "source", "source-import":
			m.sourcePanel(k.name, k.kind == "source-import")
		case "create":
			skillimport.CreatePanel(m.env, skillimport.CreateOptions{ProjectPath: m.scope.path, OnDone: done})
		case "import":
			skillimport.ImportFolderPanel(m.env, skillimport.FolderOptions{ProjectPath: m.scope.path, OnDone: done})
		case "import-github":
			skillimport.ImportGitPanel(m.env, skillimport.GitOptions{ProjectPath: m.scope.path, OnDone: done})
		case "loading":
			kit.Centered().Children(func() { kit.Spinner(32) })
		case "empty":
			ui.Dynamic(func() {
				m.version.Get()
				m.emptyPanel()
			})
		default:
			// A part of its own: a keystroke must not make the detail anew.
			kit.DynamicOn(func() bool {
				g, ok := m.skillByName(k.name)
				return ok && !matchesSearch(g, m.query.Get())
			}, func(outside bool) {
				if outside {
					m.outsideSearch()
				}
			})
			skillui.Detail(m.env, skillui.DetailOptions{
				Name: k.name, ProjectPath: m.scope.path, Skill: m.skillByName, Dialogs: m.dialogs, OpenSource: m.showSource,
			})
		}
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
