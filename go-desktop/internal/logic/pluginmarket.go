package logic

// components/plugin-market-dialog.tsx and components/plugin-market/: what the
// market lists, in which groups and order, and how a source is shown.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

const (
	otherCategory       = "other"
	officialMarketplace = "claude-plugins-official"
)

// JavaScript's toLowerCase maps in full (İ, final sigma); strings.ToLower does not.
func lower(s string) string { return cases.Lower(language.Und).String(s) }

// PluginCategory is what the category filter matches a plugin on.
func PluginCategory(p api.CCPluginMarketResponse) string {
	if p.Category == nil || *p.Category == "" {
		return otherCategory
	}
	return *p.Category
}

// PluginCategories are the choices of the filter, "other" last.
func PluginCategories(plugins []api.CCPluginMarketResponse) []string {
	out := union(mapped(plugins, PluginCategory))
	slices.SortStableFunc(out, func(a, b string) int {
		switch {
		case a == otherCategory:
			return 1
		case b == otherCategory:
			return -1
		}
		return compare(a, b)
	})
	return out
}

// PluginCategoryLabel is the translation key of a category and the text to show
// when there is no translation.
func PluginCategoryLabel(category string) (key, fallback string) {
	return "pluginCategories." + lower(category), Capitalize(category)
}

// FilterMarketPlugins keeps what matches query and category ("" for all),
// most installed first. The transient ones, just installed, stay listed though
// plugins may no longer hold them.
func FilterMarketPlugins(plugins []api.CCPluginMarketResponse, query, category string, transient []api.CCPluginMarketResponse) []api.CCPluginMarketResponse {
	query = lower(trim(query))
	matches := func(p api.CCPluginMarketResponse) bool {
		return (query == "" || strings.Contains(lower(p.Name), query) || strings.Contains(lower(p.Description), query)) &&
			(category == "" || PluginCategory(p) == category)
	}
	out := filter(plugins, matches)
	for _, p := range transient {
		if matches(p) && !slices.ContainsFunc(out, func(o api.CCPluginMarketResponse) bool { return o.ID == p.ID }) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b api.CCPluginMarketResponse) int {
		return cmp.Or(cmp.Compare(b.Installs, a.Installs), compare(a.Name, b.Name))
	})
	return out
}

// InstalledPluginsCount counts the plugins installed in scope.
func InstalledPluginsCount(plugins []api.CCPluginMarketResponse, scope string) int {
	return len(filter(plugins, func(p api.CCPluginMarketResponse) bool { return slices.Contains(p.InstalledScopes, scope) }))
}

var githubRepo = regexp.MustCompile(`github\.com/([^/]+/[^/]+?)(?:\.git)?/?$`)

// An official plugin's url points into the repo, so it is cut at "/tree/".
func marketplaceHeader(githubURL, marketplace string) (label string, isGithub bool) {
	if repo, _, _ := strings.Cut(githubURL, "/tree/"); repo != "" {
		if m := githubRepo.FindStringSubmatch(repo); m != nil {
			return m[1], true
		}
		if rest, ok := strings.CutPrefix(repo, "https://"); ok {
			return rest, false
		}
		return strings.TrimPrefix(repo, "http://"), false
	}
	return cmp.Or(marketplace, "—"), false
}

// GroupMarketPlugins groups the listed plugins by marketplace.
func GroupMarketPlugins(plugins []api.CCPluginMarketResponse) []MarketplaceGroup[api.CCPluginMarketResponse] {
	return GroupByMarketplace(plugins,
		func(p api.CCPluginMarketResponse) string { return p.Marketplace },
		func(p api.CCPluginMarketResponse) (string, bool) {
			return marketplaceHeader(p.GithubURL, p.Marketplace)
		})
}

// ExpandedMarketGroups are the keys of the open groups. A search opens all;
// otherwise manual is what the user left open, nil until they touched one, which
// opens the groups with something to install, else the first.
func ExpandedMarketGroups(groups []MarketplaceGroup[api.CCPluginMarketResponse], query string, manual []string, installed map[string]bool) []string {
	keys := func(list []MarketplaceGroup[api.CCPluginMarketResponse]) []string {
		return mapped(list, func(g MarketplaceGroup[api.CCPluginMarketResponse]) string { return g.Key })
	}
	switch {
	case query != "":
		return keys(groups)
	case manual != nil:
		return manual
	}
	open := filter(groups, func(g MarketplaceGroup[api.CCPluginMarketResponse]) bool {
		return slices.ContainsFunc(g.Items, func(p api.CCPluginMarketResponse) bool { return !installed[p.ID] })
	})
	if len(open) == 0 {
		open = groups[:min(1, len(groups))]
	}
	return keys(open)
}

// InstallablePlugins are the listed ones "install all" takes. state is
// PluginInstalls.State.
func InstallablePlugins(plugins []api.CCPluginMarketResponse, installed map[string]bool, state func(id string) string) []string {
	ids := mapped(plugins, func(p api.CCPluginMarketResponse) string { return p.ID })
	return filter(ids, func(id string) bool { return !installed[id] && state(id) != "installed" })
}

// SelectedInstallable drops the ticked plugins no longer listed or installable.
func SelectedInstallable(selected, installable []string) []string {
	return filter(selected, func(id string) bool { return slices.Contains(installable, id) })
}

// MarketplaceProtected is true of the marketplace that cannot be removed.
func MarketplaceProtected(name string) bool { return name == officialMarketplace }

// SourceLink is how a marketplace's source is shown. Icon is "claude",
// "github", "globe" or "folder"; Target is a URL, or for "folder" the path to
// reveal. The zero value shows nothing.
type SourceLink struct{ Icon, Text, Target string }

var githubGitURL = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+?)(?:\.git)?/?$`)

func MarketplaceSourceLink(name string, source api.CCMarketplaceSourceResponse) SourceLink {
	github := func(icon, repo string) SourceLink { return SourceLink{icon, repo, "https://github.com/" + repo} }
	if MarketplaceProtected(name) {
		return github("claude", "anthropics/claude-code")
	}
	switch source.Kind {
	case "github":
		return github("github", source.Repo)
	case "git":
		if m := githubGitURL.FindStringSubmatch(source.URL); m != nil {
			return github("github", m[1])
		}
		return SourceLink{"globe", source.URL, source.URL}
	case "url":
		return SourceLink{"globe", source.URL, source.URL}
	case "local":
		return SourceLink{"folder", source.Path, source.Path}
	}
	return SourceLink{}
}
