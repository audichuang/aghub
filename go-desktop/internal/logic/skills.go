package logic

// lib/skill-collision.ts, skill-group-expansion.ts, skill-tags.ts,
// source-skill-selection.ts, source-skill-url.ts and components/skill-detail-helpers.ts.

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// SkillLocation is one existing install of a skill name.
type SkillLocation struct {
	Name          string  `json:"name"`
	Agent         string  `json:"agent,omitzero"`
	SourcePath    *string `json:"source_path"`
	CanonicalPath *string `json:"canonical_path,omitzero"`
}

type SkillCollision struct {
	Name      string          `json:"name"`
	Locations []SkillLocation `json:"locations"`
	// RequiresAdvisory: some location is not known to be the shared store.
	RequiresAdvisory bool `json:"requiresAdvisory"`
}

// FindSkillCollisions lists where the selected names are already installed.
func FindSkillCollisions(selected []string, existing []SkillLocation) []SkillCollision {
	out := []SkillCollision{}
	at := map[string]int{}
	for _, skill := range existing {
		if !slices.Contains(selected, skill.Name) {
			continue
		}
		i, ok := at[skill.Name]
		if !ok {
			i = len(out)
			at[skill.Name] = i
			out = append(out, SkillCollision{Name: skill.Name})
		}
		if !slices.ContainsFunc(out[i].Locations, func(l SkillLocation) bool { return reflect.DeepEqual(l, skill) }) {
			out[i].Locations = append(out[i].Locations, skill)
			out[i].RequiresAdvisory = out[i].RequiresAdvisory || skill.CanonicalPath == nil || *skill.CanonicalPath == ""
		}
	}
	return out
}

// IsGroupExpanded: a group is open until the user closes it.
func IsGroupExpanded(overrides map[string]bool, key string) bool {
	open, ok := overrides[key]
	return open || !ok
}

// ToggleGroupExpansion returns a new map.
func ToggleGroupExpansion(overrides map[string]bool, key string) map[string]bool {
	next := maps.Clone(overrides)
	if next == nil {
		next = map[string]bool{}
	}
	next[key] = !IsGroupExpanded(overrides, key)
	return next
}

// SkillTags is the user's labels by skill name.
type SkillTags map[string][]string

// Untagged selects the skills without a tag; no tag can spell it.
const Untagged = "\x00untagged"

// NormalizeTag returns "" for a blank tag.
func NormalizeTag(raw string) string { return trim(raw) }

func sortedTags(lists ...[]string) []string {
	out := union(lists...)
	sortLocale(out)
	return out
}

func AllTags(tags SkillTags) []string {
	return sortedTags(mapped(slices.Sorted(maps.Keys(tags)), func(name string) []string { return tags[name] })...)
}

// UnionTags is every tag some of the names carry.
func UnionTags(tags SkillTags, names []string) []string {
	return sortedTags(mapped(names, func(name string) []string { return tags[name] })...)
}

// ApplyTagOp adds or removes one tag on names. It returns a new map, and false
// when there is nothing to do at all (blank tag, no names).
func ApplyTagOp(tags SkillTags, names []string, op, raw string) (SkillTags, bool) {
	tag := NormalizeTag(raw)
	if tag == "" || len(names) == 0 {
		return tags, false
	}
	next := maps.Clone(tags)
	if next == nil {
		next = SkillTags{}
	}
	for _, name := range names {
		current := next[name]
		if op == "add" {
			if !slices.Contains(current, tag) {
				next[name] = append(slices.Clone(current), tag)
			}
			continue
		}
		kept := filter(current, func(t string) bool { return t != tag })
		switch {
		case len(kept) == len(current):
		case len(kept) == 0:
			delete(next, name)
		default:
			next[name] = kept
		}
	}
	return next, true
}

// MatchesTagFilter: a row passes when it has every selected tag.
func MatchesTagFilter(row, selected []string) bool {
	return !slices.ContainsFunc(selected, func(wanted string) bool {
		if wanted == Untagged {
			return len(row) > 0
		}
		return !slices.Contains(row, wanted)
	})
}

// ToggleAgentGroup checks a shared slot as one, or unchecks it when all of it
// was checked.
func ToggleAgentGroup(selected, group []string) []string {
	if !slices.ContainsFunc(group, func(id string) bool { return !slices.Contains(selected, id) }) {
		return filter(selected, func(id string) bool { return !slices.Contains(group, id) })
	}
	return union(selected, group)
}

// ToggleSelection adds value to selected or takes it out.
func ToggleSelection(selected []string, value string) []string {
	if slices.Contains(selected, value) {
		return filter(selected, func(v string) bool { return v != value })
	}
	return append(slices.Clone(selected), value)
}

// SourceSkillURL is the page of a skill on github.com, "" for anything else.
func SourceSkillURL(source, skillPath, gitRef string) string {
	u, ok := parseURL(source)
	if !ok || u.scheme != "https" || u.host != "github.com" || u.userinfo != "" || u.port != "" || u.query != "" || u.fragment != "" {
		return ""
	}
	repo := strings.TrimSuffix(strings.TrimSuffix(u.path, "/"), ".git")
	segments := strings.Split(repo, "/")
	if len(segments) != 3 || segments[1] == "" || segments[2] == "" || strings.ContainsAny(repo, " \"<>`{}") {
		return ""
	}
	if slices.Contains(segments, ".") || slices.Contains(segments, "..") {
		return ""
	}
	parts := strings.Split(skillPath, "/")
	if slices.ContainsFunc(parts, func(p string) bool { return p == "" || p == "." || p == ".." || strings.Contains(p, "\\") }) {
		return ""
	}
	if gitRef == "" {
		gitRef = "HEAD"
	}
	return "https://github.com" + repo + "/blob/" + api.EncodeURIComponent(gitRef) + "/" + strings.Join(mapped(parts, api.EncodeURIComponent), "/")
}

func HasSupplementarySkillFiles(node api.SkillTreeNodeResponse) bool {
	return slices.ContainsFunc(node.Children, func(c api.SkillTreeNodeResponse) bool {
		return c.Name != "SKILL.md" || HasSupplementarySkillFiles(c)
	})
}

func CountTreeNodes(node api.SkillTreeNodeResponse) int {
	n := len(node.Children)
	for _, c := range node.Children {
		n += CountTreeNodes(c)
	}
	return n
}

// Installation is one agent reading a location.
type Installation struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Source string `json:"source"`
}

// LocationGroup is one path on disk and who reads it.
type LocationGroup struct {
	Key           string         `json:"key"`
	SourcePath    string         `json:"sourcePath"`
	Installations []Installation `json:"installations"`
	CanonicalPath *string        `json:"canonicalPath,omitzero"`
}

// BuildLocationGroups groups a skill's rows by path, the agents of each in the
// order of allAgents.
func BuildLocationGroups(items []api.SkillResponse, allAgents []string) []LocationGroup {
	out := []LocationGroup{}
	at := map[string]int{}
	var ids []string
	for _, item := range items {
		if item.Agent != nil && *item.Agent != "" {
			ids = append(ids, *item.Agent)
		}
	}
	order := SortAgents(ids, allAgents)
	for _, item := range items {
		if item.SourcePath == nil || *item.SourcePath == "" || item.Agent == nil || *item.Agent == "" || item.Source == nil {
			continue
		}
		path, source := *item.SourcePath, string(*item.Source)
		i, ok := at[path]
		if !ok {
			i = len(out)
			at[path] = i
			out = append(out, LocationGroup{Key: path, SourcePath: path, CanonicalPath: item.CanonicalPath})
		}
		out[i].Installations = append(out[i].Installations, Installation{*item.Agent + ":" + source, *item.Agent, source})
	}
	for _, g := range out {
		slices.SortStableFunc(g.Installations, func(a, b Installation) int {
			if d := slices.Index(order, a.Agent) - slices.Index(order, b.Agent); d != 0 {
				return d
			}
			return compare(a.Source, b.Source)
		})
	}
	slices.SortStableFunc(out, func(a, b LocationGroup) int { return compare(a.SourcePath, b.SourcePath) })
	return out
}
