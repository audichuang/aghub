package plugins

// Lifecycle operations are delegated to `claude plugin`, which has no "check
// for updates": update installs the latest or does nothing.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/atomicfile"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// InstalledInfo is what an install or update left behind.
type InstalledInfo struct {
	Scope, InstallPath, Version, InstalledAt, LastUpdated string
}

// Installer manages plugins of the configured marketplaces.
type Installer struct {
	// The official marketplace's checkout; the others are its siblings.
	marketplaceRoot string
	git             Git
	log             output.Log

	mu   sync.Mutex
	urls map[string]map[string]string // marketplace → plugin → repository
}

// NewInstaller works under ~/.claude/plugins.
func NewInstaller(git Git, log output.Log) (*Installer, error) {
	home := userHome()
	if home == "" {
		return nil, fmt.Errorf("Cannot find home directory")
	}
	return &Installer{
		marketplaceRoot: paths.Join(home, ".claude/plugins/marketplaces/"+officialMarketplace),
		git:             git, log: log, urls: map[string]map[string]string{},
	}, nil
}

func findInstalled(cli *CLI, id ID, scope InstallScope) (InstalledPlugin, bool, error) {
	list, err := cli.PluginList()
	if err != nil {
		return InstalledPlugin{}, false, err
	}
	i := slices.IndexFunc(list, func(p InstalledPlugin) bool { return p.ID == id.String() && p.Scope == scope.cli() })
	if i < 0 {
		return InstalledPlugin{}, false, nil
	}
	return list[i], true, nil
}

// IsInstalled reports id in scope.
func (in *Installer) IsInstalled(id ID, scope InstallScope) (bool, error) {
	cli, err := NewCLI(in.log)
	if err != nil {
		return false, err
	}
	_, found, err := findInstalled(cli, id, scope)
	return found, err
}

func (in *Installer) change(id ID, scope InstallScope, run func(*CLI) error) (InstalledInfo, error) {
	cli, err := NewCLI(in.log)
	if err != nil {
		return InstalledInfo{}, err
	}
	if err := run(cli); err != nil {
		return InstalledInfo{}, err
	}
	p, found, err := findInstalled(cli, id, scope)
	if err == nil && !found {
		err = fmt.Errorf("plugin %s not found in CLI list after operation", id)
	}
	if err != nil {
		return InstalledInfo{}, err
	}
	return InstalledInfo{string(scope), p.InstallPath, p.Version, p.InstalledAt, p.LastUpdated}, nil
}

// Install installs id.
func (in *Installer) Install(id ID, scope InstallScope) (InstalledInfo, error) {
	return in.change(id, scope, func(c *CLI) error { return c.PluginInstall(id, scope) })
}

// Update updates id.
func (in *Installer) Update(id ID, scope InstallScope) (InstalledInfo, error) {
	return in.change(id, scope, func(c *CLI) error { return c.PluginUpdate(id, scope) })
}

// Uninstall removes id.
func (in *Installer) Uninstall(id ID, scope InstallScope, keepData, prune bool) error {
	cli, err := NewCLI(in.log)
	if err != nil {
		return err
	}
	return cli.PluginUninstall(id, scope, keepData, prune)
}

// UpdateMarketplaces refreshes all marketplaces and names them.
func (in *Installer) UpdateMarketplaces() ([]string, error) {
	cli, err := NewCLI(in.log)
	if err != nil {
		return nil, err
	}
	cli.KillTree = true // only the server refreshes through here
	if err := cli.MarketplaceUpdate(); err != nil {
		return nil, err
	}
	entries, err := cli.MarketplaceList()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, m := range entries {
		names = append(names, m.Name)
	}
	return names, nil
}

// RepositoryURL is where id's source can be read, "" when unknown.
func (in *Installer) RepositoryURL(id ID) string {
	if !in.isMarketplace(id.Source) {
		return ""
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if url, ok := in.urls[id.Source][id.Name]; ok {
		return url
	}
	urls := in.repositoryURLs(id.Source)
	in.urls[id.Source] = urls
	return urls[id.Name]
}

// CanReinstall reports whether claude can install id again, which only
// marketplace plugins allow.
func (in *Installer) CanReinstall(id ID) bool { return in.isMarketplace(id.Source) }

// marketplacePath finds a marketplace's checkout. claude's registry wins over
// the conventional sibling, in the same order discovery reads them: a stale
// copy must not answer for the plugin the catalog shows.
func (in *Installer) marketplacePath(name string) string {
	siblings := paths.Parent(in.marketplaceRoot)
	if location, ok := knownMarketplaces(paths.Parent(siblings), in.log)[name]; ok {
		return location
	}
	return paths.Join(siblings, name)
}

func (in *Installer) isMarketplace(name string) bool {
	return paths.Exists(paths.Join(in.marketplacePath(name), ".claude-plugin/marketplace.json"))
}

// originURL reads the origin remote from the marketplace's git config.
func (in *Installer) originURL(name string) string {
	gitPath := paths.Join(in.marketplacePath(name), ".git")
	config := paths.Join(gitPath, "config")
	if !paths.IsDir(gitPath) {
		text, err := readText(gitPath)
		if err != nil {
			return ""
		}
		dir, ok := strings.CutPrefix(string(text), "gitdir:")
		if !ok {
			return ""
		}
		config = paths.Join(paths.Join(paths.Parent(gitPath), strings.TrimSpace(dir)), "config")
	}
	content, err := readText(config)
	if err != nil {
		return ""
	}
	inOrigin := false
	for line := range strings.Lines(string(content)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if !inOrigin {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return ""
		}
		if strings.TrimSpace(key) == "url" {
			return normalizeRepositoryURL(in.git, strings.TrimSpace(value))
		}
	}
	return ""
}

func stripDotSlash(path string) string {
	for strings.HasPrefix(path, "./") {
		path = path[2:]
	}
	return path
}

// repositoryURLs maps each plugin of a marketplace to where it can be read.
func (in *Installer) repositoryURLs(name string) map[string]string {
	out := map[string]string{}
	data, err := readText(paths.Join(in.marketplacePath(name), ".claude-plugin/marketplace.json"))
	if err != nil {
		return out
	}
	config, err := parseMarketplace(data, in.log)
	if err != nil {
		return out
	}
	origin := in.originURL(name)
	for _, p := range config.Plugins {
		var url string
		switch s := p.Source; s.Kind {
		case "github", "url":
			url = normalizeRepositoryURL(in.git, s.Location)
		case "git-subdir":
			url = normalizeRepositoryURL(in.git, s.Location) + "/tree/HEAD/" + stripDotSlash(s.Subdir)
		case "local":
			switch {
			case p.Homepage != nil:
				url = *p.Homepage
			case origin != "":
				url = origin + "/tree/HEAD/" + stripDotSlash(s.Location)
			default:
				continue
			}
		default:
			if p.Homepage == nil {
				continue
			}
			url = *p.Homepage
		}
		out[p.Name] = trimSuffixes(url, "/")
	}
	return out
}

// parseGitHubTreeURL splits ".../tree/<branch>/<subdir>".
func parseGitHubTreeURL(git Git, url string) (repo, subdir string, ok bool) {
	repo, rest, ok := strings.Cut(url, "/tree/")
	branch, subdir, _ := strings.Cut(rest, "/")
	if !ok || branch == "" || subdir == "" {
		return "", "", false
	}
	return normalizeRepositoryURL(git, repo), subdir, true
}

// localFallback finds the remote of a local source that is not checked out.
func localFallback(git Git, p MarketplacePlugin) (repo, subdir string, ok bool) {
	if p.Homepage == nil {
		return "", "", false
	}
	repo, subdir, ok = parseGitHubTreeURL(git, *p.Homepage)
	return repo, subdir, ok && subdir == stripDotSlash(p.Source.Location)
}

func githubOwnerRepo(git Git, url string) (owner, repo string, ok bool) {
	clean := normalizeRepositoryURL(git, url)
	if tree, _, isTree := parseGitHubTreeURL(git, clean); isTree {
		clean = tree
	}
	r, ok := git.ResolveSource(clean)
	if !ok || !r.GitHub {
		return "", "", false
	}
	return strings.Cut(r.Source, "/")
}

func stringList(v any) []string {
	items, ok := v.([]any)
	if !ok {
		items = []any{v}
	}
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func pluginRepository(git Git, p MarketplacePlugin) *string {
	switch p.Source.Kind {
	case "github", "url", "git-subdir":
		url := normalizeRepositoryURL(git, p.Source.Location)
		return &url
	case "local":
		if p.Homepage != nil {
			if repo, _, ok := parseGitHubTreeURL(git, *p.Homepage); ok {
				return &repo
			}
		}
	}
	return p.Homepage
}

// manifestFromEntry stands in for a plugin.json the plugin does not ship.
func manifestFromEntry(git Git, p MarketplacePlugin) *Manifest {
	keywords, _ := p.Extra.Get("keywords")
	list := stringList(keywords)
	if list == nil {
		tags, _ := p.Extra.Get("tags")
		list = stringList(tags)
	}
	author := Author{Name: "Unknown", URL: p.Homepage}
	if p.Author != nil {
		author.Name, author.Email = p.Author.Name, p.Author.Email
	}
	return &Manifest{
		Name: p.Name, Version: p.Version, Description: p.Description, Author: author,
		Homepage: p.Homepage, Repository: pluginRepository(git, p), Keywords: list,
	}
}

func materializedManifest(git Git, p MarketplacePlugin) *jsonc.Object {
	m := jsonc.NewObject()
	m.Set("name", p.Name)
	m.Set("description", p.Description)
	if p.Version != nil {
		m.Set("version", *p.Version)
	}
	if p.Author != nil {
		author := jsonc.NewObject()
		author.Set("name", p.Author.Name)
		if p.Author.Email != nil {
			author.Set("email", *p.Author.Email)
		}
		m.Set("author", author)
	}
	if p.Homepage != nil {
		m.Set("homepage", *p.Homepage)
	}
	if repo := pluginRepository(git, p); repo != nil {
		m.Set("repository", *repo)
	}
	for key, v := range p.Extra.All() {
		if key != "tags" {
			m.Set(key, v)
		}
	}
	return m
}

// materialize writes a plugin that has no manifest of its own, from the
// directory when there is one.
func materialize(git Git, p MarketplacePlugin, sourceDir, target string) error {
	if sourceDir != "" {
		if err := copyDir(sourceDir, target); err != nil {
			return err
		}
	}
	dir := paths.Join(target, ".claude-plugin")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return osError(err)
	}
	text, err := output.Marshal(materializedManifest(git, p))
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(filepath.Join(dir, "plugin.json"), text, 0o666); err != nil {
		return osError(err)
	}
	return nil
}
