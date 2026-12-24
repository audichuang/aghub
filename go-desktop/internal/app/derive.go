package app

import (
	"slices"

	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// group is one skill name with its rows, one per agent that reads it.
type group = page.SkillGroup

var matchesSearch = page.MatchesSkill

// activeGroup is the selected skill when the agent filter still shows it, else
// the first one shown.
func activeGroup(groups []group, selected, agent string) (group, bool) {
	var first group
	found := false
	for _, g := range groups {
		if !g.HeldBy(agent) {
			continue
		}
		if g.Name == selected {
			return g, true
		}
		if !found {
			first, found = g, true
		}
	}
	return first, found
}

// groupNamed reads the group of name as it is when called.
func (m *Model) groupNamed(name string) func() (group, bool) {
	return func() (group, bool) {
		m.version.Get()
		i := slices.IndexFunc(m.groups, func(g group) bool { return g.Name == name })
		if i < 0 {
			return group{}, false
		}
		return m.groups[i], true
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
