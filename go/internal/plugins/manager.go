package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// ScopeInfo is one scope's installation of a plugin.
type ScopeInfo struct {
	Scope, InstallPath, Version, InstalledAt, LastUpdated string
}

// Info is an installed plugin, one per id across scopes.
type Info struct {
	ID                               ID
	DisplayName, Version             string
	Description, Repository, License *string
	Author                           *Author
	Keywords                         []string
	Source                           Source
	InstallPath                      string
	Enabled                          bool
	CommitHash                       string
	Scopes                           []ScopeInfo
}

// components splits a path the way Rust compares paths: repeated and trailing
// separators and "." do not count.
func components(path string) []string {
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	out := []string{volume}
	if rest != "" && os.IsPathSeparator(rest[0]) {
		out = append(out, string(os.PathSeparator))
	}
	for _, part := range strings.FieldsFunc(rest, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(byte(r)) }) {
		if part != "." {
			out = append(out, part)
		}
	}
	return out
}

// parentDir is Path::parent: it never cleans "..". "" means none.
func parentDir(path string) string {
	separator := func(r rune) bool { return r < 0x80 && os.IsPathSeparator(byte(r)) }
	trimmed := strings.TrimRightFunc(path, separator)
	i := strings.LastIndexFunc(trimmed, separator)
	if i < 0 {
		return ""
	}
	if parent := strings.TrimRightFunc(trimmed[:i], separator); parent != "" {
		return parent
	}
	return trimmed[:i+1]
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// AllInstallPaths lists every directory that holds this plugin, the sibling
// versions in the plugin cache included.
func (p *Info) AllInstallPaths() []string {
	var out []string
	seen := map[string]bool{}
	push := func(path string) {
		key := strings.Join(components(path), "\x00")
		if isDir(path) && !seen[key] {
			seen[key] = true
			out = append(out, path)
		}
	}
	push(p.InstallPath)
	for _, scope := range p.Scopes {
		push(scope.InstallPath)
	}
	if parent := parentDir(p.InstallPath); parent != "" && strings.Contains(p.InstallPath, ".claude/plugins/cache") {
		entries, _ := os.ReadDir(parent)
		for _, e := range entries {
			push(paths.Join(parent, e.Name()))
		}
	}
	return out
}

func (p *Info) hasDir(names ...string) bool {
	return slices.ContainsFunc(p.AllInstallPaths(), func(root string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return isDir(paths.Join(root, name)) })
	})
}

// HasSkills reports a skills directory.
func (p *Info) HasSkills() bool { return p.hasDir("skills", ".claude/skills") }

// HasHooks reports a hooks directory.
func (p *Info) HasHooks() bool { return p.hasDir("hooks") }

// HasMCP reports at least one MCP server.
func (p *Info) HasMCP() bool {
	servers, err := p.ReadMCPConfig(output.Log{})
	return err == nil && len(servers) > 0
}

// ReadManifest returns the first manifest found, nil when there is none.
func (p *Info) ReadManifest() (*Manifest, error) {
	for _, root := range p.AllInstallPaths() {
		if m, err := readManifest(root); m != nil || err != nil {
			return m, err
		}
	}
	return nil, nil
}

// ReadHooks returns hooks/hooks.json by event, nil when there is none.
func (p *Info) ReadHooks() (map[string][]HookDefinition, error) {
	for _, root := range p.AllInstallPaths() {
		path := paths.Join(root, "hooks/hooks.json")
		if !paths.Exists(path) {
			continue
		}
		data, err := readText(path)
		if err != nil {
			return nil, err
		}
		return parseHooks(data)
	}
	return nil, nil
}

// ReadMCPConfig prefers .mcp.json over servers inline in a manifest.
func (p *Info) ReadMCPConfig(log output.Log) (map[string]McpServer, error) {
	roots := p.AllInstallPaths()
	for _, root := range roots {
		if data, err := readText(paths.Join(root, ".mcp.json")); err == nil {
			if servers := parseMcpJSON(data, log); servers != nil {
				return servers, nil
			}
		}
	}
	for _, root := range roots {
		if servers, err := mcpFromManifest(root); err == nil && servers != nil {
			return servers, nil
		}
	}
	return nil, nil
}

// OwnsPath reports that target lies inside one of the plugin's directories.
func (p *Info) OwnsPath(target string) bool {
	want := components(target)
	return slices.ContainsFunc(p.AllInstallPaths(), func(root string) bool {
		have := components(root)
		return len(have) <= len(want) && slices.Equal(have, want[:len(have)])
	})
}

// AllSkillsDirs lists where the plugin's skills may be, existing or not.
func (p *Info) AllSkillsDirs() []string {
	roots := p.AllInstallPaths()
	var out []string
	for _, root := range roots {
		out = append(out, paths.Join(root, "skills"), paths.Join(root, ".claude/skills"))
	}
	if m, err := p.ReadManifest(); err == nil && m != nil {
		for _, dir := range m.Skills {
			for _, root := range roots {
				out = append(out, paths.Join(root, dir))
			}
		}
	}
	return out
}

func buildInfo(id string, entries []InstalledPlugin) (*Info, bool) {
	parsed, err := ParseID(id)
	if err != nil {
		return nil, false
	}
	primary := entries[0]
	info := &Info{
		ID: parsed, DisplayName: parsed.Name, Version: primary.Version,
		Source: ParseSource(parsed.Source), InstallPath: primary.InstallPath,
	}
	if m, err := readManifest(primary.InstallPath); err == nil && m != nil {
		info.Description, info.Repository, info.License = &m.Description, m.Repository, m.License
		info.Keywords = m.Keywords
		if !m.Author.IsEmpty() {
			info.Author = &m.Author
		}
	}
	for _, e := range entries {
		scope := e.Scope
		if scope == "user" {
			scope = "global"
		}
		info.Scopes = append(info.Scopes, ScopeInfo{scope, e.InstallPath, e.Version, e.InstalledAt, e.LastUpdated})
		info.Enabled = info.Enabled || e.Enabled
	}
	return info, true
}

// load groups `claude plugin list` by id. Plugins keep the order claude lists
// them in; the Rust build's order is random.
func load(log output.Log) ([]*Info, error) {
	cli, err := NewCLI(log)
	if err != nil {
		return nil, err
	}
	entries, err := cli.PluginList()
	if err != nil {
		return nil, err
	}
	var ids []string
	byID := map[string][]InstalledPlugin{}
	for _, e := range entries {
		if byID[e.ID] == nil {
			ids = append(ids, e.ID)
		}
		byID[e.ID] = append(byID[e.ID], e)
	}
	var out []*Info
	for _, id := range ids {
		if info, ok := buildInfo(id, byID[id]); ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// Manager is the installed plugins and our settings for them.
type Manager struct {
	Settings Settings
	Plugins  []*Info
	log      output.Log
}

// NewManager reads settings.json, then asks claude for the installed plugins.
func NewManager(log output.Log) (*Manager, error) {
	path, err := SettingsPath()
	if err != nil {
		return nil, err
	}
	settings, err := LoadSettings(path, log)
	if err != nil {
		return nil, err
	}
	installed, err := load(log)
	if err != nil {
		return nil, err
	}
	return &Manager{settings, installed, log}, nil
}

// Get returns the plugin with id, nil when it is not installed.
func (m *Manager) Get(id ID) *Info {
	if i := slices.IndexFunc(m.Plugins, func(p *Info) bool { return p.ID == id }); i >= 0 {
		return m.Plugins[i]
	}
	return nil
}

// Owning returns the plugin that holds path, nil when none does.
func (m *Manager) Owning(path string) *Info {
	if i := slices.IndexFunc(m.Plugins, func(p *Info) bool { return p.OwnsPath(path) }); i >= 0 {
		return m.Plugins[i]
	}
	return nil
}

// IsEnabled is false for a plugin that is not installed.
func (m *Manager) IsEnabled(id ID) bool {
	p := m.Get(id)
	return p != nil && p.Enabled
}

func (m *Manager) toggle(run func(*CLI) error) error {
	cli, err := NewCLI(m.log)
	if err != nil {
		return err
	}
	if err := run(cli); err != nil {
		return err
	}
	installed, err := load(m.log)
	if err == nil {
		m.Plugins = installed
	}
	return err
}

// Enable enables id and reloads; an empty scope leaves the choice to claude.
func (m *Manager) Enable(id ID, scope InstallScope) error {
	return m.toggle(func(c *CLI) error { return c.PluginEnable(id, scope) })
}

// Disable disables id and reloads.
func (m *Manager) Disable(id ID, scope InstallScope) error {
	return m.toggle(func(c *CLI) error { return c.PluginDisable(id, scope) })
}

func (m *Manager) updateConfig(mutate func(*jsonc.Object)) error {
	path, err := SettingsPath()
	if err != nil {
		return err
	}
	if err := UpdateSettings(path, m.log, mutate); err != nil {
		return err
	}
	mutate(m.Settings.PluginConfig)
	return nil
}

// SetConfig stores a plugin's user config. Objects in it must be *jsonc.Object, or
// any value encoding/json can write.
func (m *Manager) SetConfig(id ID, config any) error {
	return m.updateConfig(func(o *jsonc.Object) { o.Set(id.String(), config) })
}

// RemoveConfig drops a plugin's user config.
func (m *Manager) RemoveConfig(id ID) error {
	return m.updateConfig(func(o *jsonc.Object) { o.Delete(id.String()) })
}

// Root is a directory a plugin owns.
type Root struct{ Plugin, Path string }

// Backstop expiry: claude also lists sources that never touch
// installed_plugins.json.
const rootsTTL = 10 * time.Second

type registryKey struct {
	path        string
	exists      bool
	mtime, size int64
}

func keyOf(path string) registryKey {
	key := registryKey{path: path}
	if info, err := os.Stat(path); err == nil {
		key.exists, key.mtime, key.size = true, info.ModTime().UnixNano(), info.Size()
	}
	return key
}

type rootsCache struct {
	sync.Mutex
	filled bool
	key    registryKey
	at     time.Time
	roots  []Root
}

// cached returns the roots stored for key, else runs load. A failed load is not
// stored and yields nothing.
func (c *rootsCache) cached(key registryKey, now time.Time, load func() ([]Root, error)) []Root {
	c.Lock()
	hit := c.filled && c.key == key && now.Sub(c.at) < rootsTTL
	roots := c.roots
	c.Unlock()
	if hit {
		return roots
	}
	roots, err := load()
	if err != nil {
		return nil
	}
	c.Lock()
	defer c.Unlock()
	c.filled, c.key, c.at, c.roots = true, key, now, roots
	return roots
}

var ownedRoots rootsCache

// OwnedRoots lists every installed plugin's directories, what skill mutations
// use to refuse plugin-owned skills. It fails open: nothing when the list
// cannot be read. Cached, keyed on installed_plugins.json.
func OwnedRoots(log output.Log) []Root {
	// ~/.claude only, not CLAUDE_CONFIG_DIR, as the Rust build.
	registry := ".claude/plugins/installed_plugins.json"
	if home := userHome(); home != "" {
		registry = paths.Join(home, registry)
	}
	return ownedRoots.cached(keyOf(registry), time.Now(), func() ([]Root, error) {
		m, err := NewManager(log)
		if err != nil {
			return nil, err
		}
		var roots []Root
		for _, p := range m.Plugins {
			for _, root := range p.AllInstallPaths() {
				roots = append(roots, Root{p.DisplayName, root})
			}
		}
		return roots, nil
	})
}
