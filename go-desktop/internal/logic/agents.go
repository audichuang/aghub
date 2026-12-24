package logic

// lib/utils.ts, lib/sidebar-navigation.ts, lib/plugin-version.ts,
// lib/group-plugins-by-marketplace.ts and hooks/use-agent-name.ts.

import (
	"regexp"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// compareAgents puts known agents in the server's order, then the rest by id.
func compareAgents(a, b string, all []string) int {
	i, j := slices.Index(all, a), slices.Index(all, b)
	switch {
	case i < 0 && j < 0:
		return compare(a, b)
	case i < 0:
		return 1
	case j < 0:
		return -1
	}
	return i - j
}

// SortAgents returns agents in the order of all.
func SortAgents(agents, all []string) []string {
	out := slices.Clone(agents)
	slices.SortStableFunc(out, func(a, b string) int { return compareAgents(a, b, all) })
	return out
}

// SortByAgent is SortAgents for rows; a row of no agent counts as "default".
func SortByAgent[T any](items []T, all []string, agent func(T) *string) []T {
	id := func(v T) string {
		if a := agent(v); a != nil {
			return *a
		}
		return "default"
	}
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b T) int { return compareAgents(id(a), id(b), all) })
	return out
}

// FilterByAgentIDs drops the rows of other agents; rows of none stay.
func FilterByAgentIDs[T any](items []T, ids []string, agent func(T) string) []T {
	return filter(items, func(v T) bool { return agent(v) == "" || slices.Contains(ids, agent(v)) })
}

// AgentDisplayName is the server's name for an agent, else its id capitalized.
func AgentDisplayName(id string, agents []api.AgentInfo) string {
	if i := slices.IndexFunc(agents, func(a api.AgentInfo) bool { return a.ID == id }); i >= 0 {
		return agents[i].DisplayName
	}
	return Capitalize(id)
}

// AvailableAgent is a roster entry with what was detected and the user's choice.
type AvailableAgent struct {
	api.AgentInfo
	Availability         api.AgentAvailabilityDto
	IsDisabled, IsUsable bool
}

// MergeAvailability is providers/agent-availability.tsx: an agent nothing was
// detected for is unavailable.
func MergeAvailability(agents []api.AgentInfo, detected []api.AgentAvailabilityDto, disabled []string) []AvailableAgent {
	return mapped(agents, func(a api.AgentInfo) AvailableAgent {
		found := api.AgentAvailabilityDto{ID: a.ID}
		if i := slices.IndexFunc(detected, func(d api.AgentAvailabilityDto) bool { return d.ID == a.ID }); i >= 0 {
			found = detected[i]
		}
		off := slices.Contains(disabled, a.ID)
		return AvailableAgent{a, found, off, found.IsAvailable && !off}
	})
}

var (
	semver  = regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-+][\w.-]+)?$`)
	gitHash = regexp.MustCompile(`(?i)^[0-9a-f]{7,40}$`)
)

func FormatPluginVersion(version string) string {
	switch {
	case version == "":
		return "unknown"
	case version == "latest" || strings.HasPrefix(version, "v") || strings.HasPrefix(version, "#"):
		return version
	case gitHash.MatchString(version):
		return "#" + version
	case semver.MatchString(version):
		return "v" + version
	}
	return version
}

// MarketplaceGroup is the plugins of one marketplace.
type MarketplaceGroup[T any] struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	IsGithub bool   `json:"isGithub"`
	Items    []T    `json:"items"`
}

// GroupByMarketplace puts the official marketplace first, then sorts by label.
func GroupByMarketplace[T any](items []T, key func(T) string, header func(T) (label string, isGithub bool)) []MarketplaceGroup[T] {
	out := []MarketplaceGroup[T]{}
	at := map[string]int{}
	for _, item := range items {
		k := key(item)
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			label, github := header(item)
			out = append(out, MarketplaceGroup[T]{Key: k, Label: label, IsGithub: github})
		}
		out[i].Items = append(out[i].Items, item)
	}
	const official = "claude-plugins-official"
	slices.SortStableFunc(out, func(a, b MarketplaceGroup[T]) int {
		if (a.Key == official) != (b.Key == official) {
			if a.Key == official {
				return -1
			}
			return 1
		}
		return compare(a.Label, b.Label)
	})
	return out
}

// PluginMarketplaceKey is what follows the last "@" of a plugin id.
func PluginMarketplaceKey(id string) string {
	if at := strings.LastIndexByte(id, '@'); at >= 0 {
		return id[at+1:]
	}
	return ""
}
