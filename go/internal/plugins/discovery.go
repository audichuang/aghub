package plugins

// Discovery merges what marketplaces offer with what is installed and how
// often each plugin was installed.

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// CatalogAuthor is a marketplace's idea of an author.
type CatalogAuthor struct {
	Name  string
	Email *string
}

// CatalogSource is where a marketplace gets a plugin. Kind is "local",
// "github", "url" ("git" in a PluginInfo), "git-subdir" or "npm".
type CatalogSource struct {
	Kind              string
	Location          string // path, repo, url or package
	Subdir            string // git-subdir
	Ref, SHA          *string
	Version, Registry *string // npm
}

// listed is the source a catalog entry reports, which drops the ref of
// everything a marketplace declares.
func (s CatalogSource) listed() CatalogSource {
	if s.Kind == "url" {
		s.Kind = "git"
	}
	s.Ref = nil
	return s
}

// DisplayName is the source as one string.
func (s CatalogSource) DisplayName() string {
	if s.Kind == "git-subdir" {
		return "git-subdir:" + s.Location + "/" + s.Subdir
	}
	return s.Kind + ":" + s.Location
}

// commit is the pinned revision of a git source.
func (s CatalogSource) commit() *string {
	switch s.Kind {
	case "github", "url", "git-subdir":
		return s.SHA
	}
	return nil
}

func decodeCatalogSource(v any) (s CatalogSource, err error) {
	switch v := v.(type) {
	case string:
		return CatalogSource{Kind: "local", Location: v}, nil
	case *jsonc.Object:
		required := func(key string, into *string) {
			if err != nil {
				return
			}
			x, ok := v.Get(key)
			switch text, isString := x.(string); {
			case !ok:
				err = fmt.Errorf("Marketplace source field '%s' is required", key)
			case !isString || text == "":
				err = fmt.Errorf("Marketplace source field '%s' must be a string", key)
			default:
				*into = text
			}
		}
		optional := func(key string, into **string) {
			if err != nil {
				return
			}
			if x, ok := v.Get(key); ok && intoOption(into)(x) != nil {
				err = fmt.Errorf("Marketplace source field '%s' must be a string", key)
			}
		}
		required("source", &s.Kind)
		if err != nil {
			return s, err
		}
		switch s.Kind {
		case "github":
			required("repo", &s.Location)
			optional("ref", &s.Ref)
			optional("sha", &s.SHA)
		case "url":
			required("url", &s.Location)
			optional("sha", &s.SHA)
		case "git-subdir":
			required("url", &s.Location)
			required("path", &s.Subdir)
			optional("ref", &s.Ref)
			optional("sha", &s.SHA)
		case "npm":
			required("package", &s.Location)
			optional("version", &s.Version)
			optional("registry", &s.Registry)
		default:
			return s, fmt.Errorf("Unsupported marketplace source type: %s", s.Kind)
		}
		return s, err
	}
	return s, errors.New("Marketplace source must be a string path or object")
}

// MarketplacePlugin is one plugin of a marketplace.json.
type MarketplacePlugin struct {
	Name, Description           string
	Version, Category, Homepage *string
	Author                      *CatalogAuthor
	Source                      CatalogSource
	Extra                       *jsonc.Object // every other member
}

func decodeCatalogAuthor(v any, a *CatalogAuthor, name string) error {
	return decodeStruct(v, name, []field{
		{name: "name", set: intoString(&a.Name)},
		{name: "email", optional: true, set: intoOption(&a.Email)},
	})
}

func decodeMarketplacePlugin(v any) (p MarketplacePlugin, err error) {
	o, ok := v.(*jsonc.Object)
	if !ok {
		return p, invalidType(v, "struct MarketplacePlugin")
	}
	opt := func(name string, set func(any) error) field { return field{name: name, optional: true, set: set} }
	known := []field{
		{name: "name", set: intoString(&p.Name)},
		opt("description", intoString(&p.Description)),
		opt("version", intoOption(&p.Version)),
		opt("author", optionally(func(v any) error {
			p.Author = &CatalogAuthor{}
			return decodeCatalogAuthor(v, p.Author, "MarketplaceAuthor")
		})),
		{name: "source", set: func(v any) (err error) {
			p.Source, err = decodeCatalogSource(v)
			return err
		}},
		opt("category", intoOption(&p.Category)),
		opt("homepage", intoOption(&p.Homepage)),
	}
	if err := decodeFields(o, known); err != nil {
		return p, err
	}
	p.Extra = jsonc.NewObject()
	for key, v := range o.All() {
		if !slices.ContainsFunc(known, func(f field) bool { return f.name == key }) {
			p.Extra.Set(key, v)
		}
	}
	return p, nil
}

// MarketplaceConfig is a marketplace.json.
type MarketplaceConfig struct {
	Name    string
	Owner   CatalogAuthor
	Plugins []MarketplacePlugin
}

// parseMarketplace skips the plugins it cannot read: third-party catalogs must
// not vanish over one entry.
func parseMarketplace(data []byte, log output.Log) (*MarketplaceConfig, error) {
	v, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	c := &MarketplaceConfig{}
	err = decodeStruct(v, "MarketplaceConfig", []field{
		{name: "name", set: intoString(&c.Name)},
		{name: "owner", set: func(v any) error { return decodeCatalogAuthor(v, &c.Owner, "MarketplaceOwner") }},
		{name: "plugins", set: func(v any) error {
			list, ok := v.([]any)
			if !ok {
				return invalidType(v, "a sequence")
			}
			c.Plugins = lenient(list, "marketplace plugin", log, decodeMarketplacePlugin)
			return nil
		}},
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// knownMarketplaces maps names to roots as claude recorded them. A "directory"
// source stays where the user pointed it, so only this file knows where.
func knownMarketplaces(pluginsDir string, log output.Log) map[string]string {
	path := paths.Join(pluginsDir, "known_marketplaces.json")
	out := map[string]string{}
	data, err := readText(path)
	if err != nil {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			log.Warnf("Cannot read %s: %s", paths.Native(path), err)
		}
		return out
	}
	var entries map[string]*string
	v, err := parseJSON(data)
	if err == nil {
		err = mapOf(&entries, func(v any, location **string) error {
			return decodeStruct(v, "KnownMarketplaceEntry", []field{
				{name: "installLocation", optional: true, set: intoOption(location)},
			})
		})(v)
	}
	if err != nil {
		log.Warnf("Failed to parse %s: %s", paths.Native(path), err)
		return out
	}
	for name, location := range entries {
		if location != nil && *location != "" {
			out[name] = *location
		}
	}
	return out
}

// loadMarketplace reads one root's manifest; nil (and a warning) if it cannot.
func loadMarketplace(root string, log output.Log) *MarketplaceConfig {
	path := paths.Join(root, ".claude-plugin/marketplace.json")
	if _, err := os.Stat(path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warnf("Cannot check manifest at %s: %s", paths.Native(path), osError(err))
		}
		return nil
	}
	data, err := readText(path)
	if err != nil {
		log.Warnf("Failed to read %s: %s", paths.Native(path), err)
		return nil
	}
	config, err := parseMarketplace(data, log)
	if err != nil {
		log.Warnf("Failed to parse %s: %s", paths.Native(path), err)
	}
	return config
}

// PluginInfo is a catalog entry.
type PluginInfo struct {
	ID, Name, Description        string
	Version, Category            *string
	Author                       *CatalogAuthor
	Source                       CatalogSource
	Marketplace                  string
	LocalPath                    *string
	Installed                    bool
	Enabled                      *bool
	InstallCount                 *uint64
	Homepage, Repository, GitSHA *string
	Keywords                     []string
	HasMCP, HasSkills, HasHooks  bool
}

// DisplayVersion falls back to the short commit, then "latest".
func (p *PluginInfo) DisplayVersion() string {
	switch {
	case p.Version != nil:
		return *p.Version
	case p.GitSHA != nil:
		return (*p.GitSHA)[:min(8, len(*p.GitSHA))]
	}
	return "latest"
}

func githubOwner(git Git, reference string) string {
	r, ok := git.ResolveSource(reference)
	if !ok {
		return ""
	}
	owner, _, _ := strings.Cut(r.Source, "/")
	return owner
}

// DisplayAuthor falls back to the owner of the source, then of the homepage.
func (p *PluginInfo) DisplayAuthor(git Git) string {
	if p.Author != nil {
		if name := strings.TrimSpace(p.Author.Name); name != "" {
			return name
		}
	}
	owner := ""
	switch p.Source.Kind {
	case "github", "git", "git-subdir":
		owner = githubOwner(git, p.Source.Location)
	case "npm":
		if scoped, ok := strings.CutPrefix(p.Source.Location, "@"); ok {
			owner, _, _ = strings.Cut(scoped, "/")
		}
	}
	if owner == "" && p.Homepage != nil {
		owner = githubOwner(git, *p.Homepage)
	}
	return owner
}

// GitHubURL is where to read about the plugin, "" when unknown.
func (p *PluginInfo) GitHubURL(git Git) string {
	switch p.Source.Kind {
	case "github":
		return "https://github.com/" + p.Source.Location
	case "git", "git-subdir":
		if r, ok := git.ResolveSource(p.Source.Location); ok {
			return trimRepo(r.URL)
		}
		return p.Source.Location
	case "local":
		if p.Homepage != nil && strings.Contains(*p.Homepage, "github.com") {
			return trimRepo(*p.Homepage)
		}
		if p.Marketplace == officialMarketplace {
			path := p.Source.Location
			for strings.HasPrefix(path, "./") {
				path = path[2:]
			}
			return "https://github.com/anthropics/claude-plugins-official/tree/main/" + path
		}
	}
	return ""
}

// DiscoveryConfig is where discovery looks.
type DiscoveryConfig struct {
	PluginsDir, MarketplacesSubdir string
}

// DefaultDiscoveryConfig is ~/.claude/plugins.
func DefaultDiscoveryConfig() DiscoveryConfig {
	dir := paths.Join(os.TempDir(), "aghub/claude/plugins")
	if home := userHome(); home != "" {
		dir = paths.Join(home, ".claude/plugins")
	} else if config := paths.ConfigDir(); config != "" {
		dir = paths.Join(config, "aghub/claude/plugins")
	}
	return DiscoveryConfig{dir, "marketplaces"}
}

// Registry is the merged plugin catalog.
type Registry struct {
	plugins       map[string]*PluginInfo
	installCounts map[string]uint64
	config        DiscoveryConfig
	log           output.Log
}

func newRegistry(config DiscoveryConfig, log output.Log) *Registry {
	return &Registry{map[string]*PluginInfo{}, map[string]uint64{}, config, log}
}

// NewRegistry reads the install counts, the marketplaces and the installed
// plugins.
func NewRegistry(config DiscoveryConfig, log output.Log) (*Registry, error) {
	r := newRegistry(config, log)
	if err := r.loadInstallCounts(); err != nil {
		return nil, err
	}
	if err := r.scanMarketplaces(); err != nil {
		return nil, err
	}
	r.scanLocalInstalls()
	log.Debugf("UnifiedPluginRegistry initialized with %d plugins", len(r.plugins))
	return r, nil
}

// All returns every plugin, by id.
func (r *Registry) All() []*PluginInfo {
	out := []*PluginInfo{}
	for _, id := range slices.Sorted(maps.Keys(r.plugins)) {
		out = append(out, r.plugins[id])
	}
	return out
}

// Get returns a plugin, nil when unknown.
func (r *Registry) Get(id string) *PluginInfo { return r.plugins[id] }

func (r *Registry) loadInstallCounts() error {
	read := func(name string, decode func(any) error) error {
		path := paths.Join(r.config.PluginsDir, name)
		if !paths.Exists(path) {
			return nil
		}
		data, err := readText(path)
		if err != nil {
			return err
		}
		// A file of another shape is ignored.
		if v, err := parseJSON(data); err == nil {
			_ = decode(v)
		}
		return nil
	}
	count := func(p **uint64) func(any) error {
		return optionally(func(v any) error {
			*p = new(uint64)
			return intoUint(*p, 64)(v)
		})
	}
	// Claude Code's richer cache, keyed "name@marketplace" like our ids.
	err := read("plugin-catalog-cache.json", func(v any) error {
		var entries map[string]*uint64
		err := decodeStruct(v, "PluginCatalogCache", []field{{name: "catalog", set: func(v any) error {
			return decodeStruct(v, "PluginCatalog", []field{{name: "plugins", set: mapOf(&entries,
				func(v any, installs **uint64) error {
					return decodeStruct(v, "PluginCatalogEntry", []field{
						{name: "unique_installs", optional: true, set: count(installs)},
					})
				})}})
		}}})
		if err == nil {
			for id, installs := range entries {
				if installs != nil {
					r.installCounts[id] = *installs
				}
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	// The flat file older versions wrote.
	return read("install-counts-cache.json", func(v any) error {
		type entry struct {
			plugin   string
			installs uint64
		}
		var entries []entry
		err := decodeStruct(v, "InstallCountsCache", []field{{name: "counts", set: listOf(&entries,
			func(v any, e *entry) error {
				return decodeStruct(v, "InstallCountEntry", []field{
					{name: "plugin", set: intoString(&e.plugin)},
					{name: "unique_installs", set: intoUint(&e.installs, 64)},
				})
			})}})
		if err == nil {
			for _, e := range entries {
				if _, ok := r.installCounts[e.plugin]; !ok {
					r.installCounts[e.plugin] = e.installs
				}
			}
		}
		return err
	})
}

// marketplaceRoots lists the roots claude recorded first, then whatever was
// copied under marketplaces/, each directory once.
func (r *Registry) marketplaceRoots() []string {
	known := knownMarketplaces(r.config.PluginsDir, r.log)
	var roots []string
	for _, name := range slices.Sorted(maps.Keys(known)) {
		roots = append(roots, known[name])
	}
	dir := paths.Join(r.config.PluginsDir, r.config.MarketplacesSubdir)
	if !paths.Exists(dir) {
		r.log.Warnf("Marketplaces directory not found: %s", paths.Native(dir))
	} else if entries, err := os.ReadDir(dir); err != nil {
		r.log.Warnf("Cannot scan %s: %s", paths.Native(dir), osError(err))
	} else {
		for _, e := range entries {
			if e.IsDir() {
				roots = append(roots, paths.Join(dir, e.Name()))
			}
		}
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(roots, func(root string) bool {
		key, err := filepath.EvalSymlinks(root)
		if err != nil {
			key = root
		}
		dup := seen[key]
		seen[key] = true
		return dup
	})
}

func (r *Registry) scanMarketplaces() error {
	seen := map[string]bool{}
	for _, root := range r.marketplaceRoots() {
		config := loadMarketplace(root, r.log)
		if config == nil || seen[config.Name] {
			continue
		}
		seen[config.Name] = true
		r.log.Debugf("Scanning marketplace '%s' with %d plugins", config.Name, len(config.Plugins))
		for _, def := range config.Plugins {
			info := &PluginInfo{
				ID: def.Name + "@" + config.Name, Name: def.Name, Description: def.Description,
				Version: def.Version, Category: def.Category, Homepage: def.Homepage,
				Author: def.Author, Source: def.Source.listed(), Marketplace: config.Name,
				GitSHA: def.Source.commit(), Keywords: []string{},
			}
			if info.Author == nil {
				info.Author = &CatalogAuthor{config.Owner.Name, config.Owner.Email}
			}
			if n, ok := r.installCounts[info.ID]; ok {
				info.InstallCount = &n
			}
			if def.Source.Kind == "local" {
				path := def.Source.Location
				for strings.HasPrefix(path, "./") {
					path = path[2:]
				}
				if local := paths.Join(root, path); paths.Exists(local) {
					info.LocalPath = &local
					enrichFromManifest(local, info, r.log)
				}
			}
			r.plugins[info.ID] = info
		}
	}
	return nil
}

func enrichFromManifest(dir string, info *PluginInfo, log output.Log) {
	path := findManifest(dir)
	if path == "" {
		return
	}
	data, err := readText(path)
	if err != nil {
		return
	}
	v, err := parseJSON(data)
	if err != nil {
		return
	}
	if m, err := decodeManifest(v); err != nil {
		log.Debugf("Failed to parse plugin manifest: %s", err)
	} else {
		if info.Version == nil {
			info.Version = m.Version
		}
		if info.Author == nil && !m.Author.IsEmpty() {
			info.Author = &CatalogAuthor{m.Author.Name, m.Author.Email}
		}
		if info.Homepage == nil {
			info.Homepage = m.Homepage
		}
		if info.Repository == nil {
			info.Repository = m.Repository
		}
		if len(info.Keywords) == 0 && m.Keywords != nil {
			info.Keywords = m.Keywords
		}
	}
	o, _ := v.(*jsonc.Object)
	has := func(key string) bool {
		_, ok := o.Get(key)
		return ok
	}
	info.HasMCP = has("mcpServers") || has("mcp_servers")
	skills, _ := o.Get("skills")
	info.HasSkills = skills != nil
	info.HasHooks = has("hooks") || paths.Exists(paths.Join(dir, "hooks")) || paths.Exists(paths.Join(dir, "hooks.json"))
}

func (r *Registry) scanLocalInstalls() {
	manager, err := NewManager(r.log)
	if err != nil {
		// Only what was being attempted, not the whole chain.
		message := err.Error()
		var link *model.ContextError
		if errors.As(err, &link) {
			message = link.Context
		}
		r.log.Warnf("Failed to load installed plugins: %s", message)
		return
	}
	r.log.Debugf("Found %d installed plugins", len(manager.Plugins))
	for _, p := range manager.Plugins {
		id := p.ID.String()
		local, enabled := p.InstallPath, p.Enabled
		if info := r.plugins[id]; info != nil {
			info.Installed, info.Enabled, info.LocalPath = true, &enabled, &local
			info.HasMCP = info.HasMCP || p.HasMCP()
			info.HasSkills = info.HasSkills || p.HasSkills()
			info.HasHooks = info.HasHooks || p.HasHooks()
			if info.Version == nil && p.Version != "" {
				info.Version = &p.Version
			}
			continue
		}
		info := &PluginInfo{
			ID: id, Name: p.ID.Name, Marketplace: p.ID.Source,
			Source:    CatalogSource{Kind: "local", Location: p.InstallPath},
			LocalPath: &local, Installed: true, Enabled: &enabled, Keywords: []string{},
			HasMCP: p.HasMCP(), HasSkills: p.HasSkills(), HasHooks: p.HasHooks(),
		}
		if p.Version != "" {
			info.Version = &p.Version
		}
		if p.CommitHash != "" {
			info.GitSHA = &p.CommitHash
		}
		if n, ok := r.installCounts[id]; ok {
			info.InstallCount = &n
		}
		r.plugins[id] = info
	}
}
