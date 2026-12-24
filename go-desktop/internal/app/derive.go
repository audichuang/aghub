package app

import (
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// group is one skill name with its rows, one per agent that reads it.
type group struct {
	Name  string
	Items []api.Skill
}

func (g group) description() string {
	for _, s := range g.Items {
		if s.Description != "" {
			return s.Description
		}
	}
	return ""
}

func (g group) heldBy(agent string) bool {
	return agent == "" || slices.ContainsFunc(g.Items, func(s api.Skill) bool { return s.Agent == agent })
}

// groupByName drops the rows of agents that are not usable and groups the rest
// in order of first appearance.
func groupByName(skills []api.Skill, usable map[string]bool) []group {
	var out []group
	at := map[string]int{}
	for _, s := range skills {
		if s.Agent != "" && !usable[s.Agent] {
			continue
		}
		i, ok := at[s.Name]
		if !ok {
			i = len(out)
			at[s.Name] = i
			out = append(out, group{Name: s.Name})
		}
		out[i].Items = append(out[i].Items, s)
	}
	return out
}

// activeGroup is the selected skill when the agent filter still shows it, else
// the first one shown.
func activeGroup(groups []group, selected, agent string) (group, bool) {
	var first group
	found := false
	for _, g := range groups {
		if !g.heldBy(agent) {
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

func matchesSearch(g group, query string) bool {
	return strings.TrimSpace(query) == "" || matches(query, g.Name) || matches(query, g.description())
}

// sourceGroup is the skills of one source of the lock; Source is "" for those
// the lock has no record of.
type sourceGroup struct {
	Source string
	Skills []group
}

// bySource is the list as it shows: filtered, then grouped by source, the
// sources and the skills in each sorted by name (starred first), and the
// unrecorded ones last.
func bySource(groups []group, lock []api.LockEntry, query, agent string, starred map[string]bool) []sourceGroup {
	source := map[string]string{}
	for _, e := range lock {
		if _, ok := source[e.Name]; !ok {
			source[e.Name] = e.Source
		}
	}
	byKey := map[string][]group{}
	for _, g := range groups {
		if g.heldBy(agent) && matchesSearch(g, query) {
			byKey[source[g.Name]] = append(byKey[source[g.Name]], g)
		}
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	compare := collate.New(language.Und).CompareString // as localeCompare
	slices.SortFunc(keys, func(a, b string) int {
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return compare(a, b)
	})
	out := make([]sourceGroup, 0, len(keys))
	for _, k := range keys {
		skills := byKey[k]
		slices.SortStableFunc(skills, func(a, b group) int {
			if starred[a.Name] != starred[b.Name] {
				if starred[a.Name] {
					return -1
				}
				return 1
			}
			return compare(a.Name, b.Name)
		})
		out = append(out, sourceGroup{Source: k, Skills: skills})
	}
	return out
}

// pendingUpdates counts what "update all" would send: available updates whose
// source the lock records.
func pendingUpdates(updates []api.Update, lock []api.LockEntry) int {
	recorded := map[string]bool{}
	for _, e := range lock {
		recorded[e.Name] = true
	}
	n := 0
	for _, u := range updates {
		if u.Status == "updateAvailable" && recorded[u.Name] {
			n++
		}
	}
	return n
}
