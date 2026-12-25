package api

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/skill"
)

func init() {
	handle("GET /plugins", listPlugins)
	handle("GET /plugins/detail", pluginDetail)
	handle("POST /plugins/enable", togglePlugin("enable", "PLUGIN_ENABLE_FAILED", (*plugins.Manager).Enable))
	handle("POST /plugins/disable", togglePlugin("disable", "PLUGIN_DISABLE_FAILED", (*plugins.Manager).Disable))
	handle("POST /plugins/install", installPlugin)
	handle("POST /plugins/uninstall", uninstallPlugin)
	handle("POST /plugins/update", updatePlugin)
	handle("GET /plugins/config", getPluginConfig)
	handle("POST /plugins/config", setPluginConfig)
	handle("DELETE /plugins/config", removePluginConfig)
	handle("POST /plugins/open-folder", openPluginFolder)
	handle("POST /plugins/open-skill-in-editor", openPluginSkill)
	handle("POST /plugins/prune", prunePlugins)
	handle("POST /plugins/validate", validatePlugin)
	handle("GET /plugins/cli/status", claudeStatus)
	handle("GET /plugins/marketplaces", listMarketplaces)
	handle("POST /plugins/marketplaces", addMarketplace)
	handle("DELETE /plugins/marketplaces/{name}", removeMarketplace)
	handle("POST /plugins/marketplaces/{name}/update", updateMarketplace)
	handle("GET /plugins-market", pluginMarket)
	handle("POST /plugins-market/update", updatePluginMarket)
}

func badRequest(message string) error { return fail(http.StatusBadRequest, "BAD_REQUEST", message) }

func notFound(message string) error { return fail(http.StatusNotFound, "NOT_FOUND", message) }

func pluginID(s string) (plugins.ID, error) {
	id, err := plugins.ParseID(s)
	if err != nil {
		return id, badRequest("Invalid plugin ID: " + err.Error())
	}
	return id, nil
}

func (r *request) installScope(s string) (plugins.InstallScope, error) {
	switch s {
	case "global", "user", "project", "local", "managed":
		return plugins.ParseInstallScope(s, r.server.log), nil
	}
	return "", badRequest("Invalid scope '" + s + "'. Use 'global', 'project', 'local', or 'managed'")
}

func scopeName(s string) string {
	if s == "user" {
		return "global"
	}
	return s
}

// pluginFailure logs the cause and answers without it: claude's words can hold
// paths.
func (r *request) pluginFailure(status int, code, message string, cause error) error {
	r.server.logf("%s: %v", message, cause)
	if errors.As(cause, new(*model.Error)) {
		return cause // the mutation lock, which names no path
	}
	var zip *plugins.ZipError
	if errors.As(cause, &zip) {
		message += ". " + zip.Text // made for users, without local paths
	}
	return fail(status, code, message)
}

// applyPlugins runs a claude operation that may need git.
func (r *request) applyPlugins(installer *plugins.Installer, req plugins.Request) (plugins.Result, error) {
	// The keyring is read only when a ZIP has to be downloaded.
	installer.Token = func(source string) string { return r.sourceAuth().token(source) }
	req.Archive, req.StrictArchive = r.archive, true
	out, err := installer.Apply(req)
	if out.ViaZip {
		r.note.observe(nil)
	}
	var zip *plugins.ZipError
	if errors.As(err, &zip) && zip.Blocked != nil {
		r.note.observe(zip.Blocked)
	}
	return out, err
}

// withNotes is message and what the user should know about how it went.
func withNotes(message string, notes []string) string {
	return strings.Join(append([]string{message}, notes...), ". ")
}

func (r *request) pluginManager() (*plugins.Manager, error) {
	manager, err := plugins.NewManager(r.server.log)
	if err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to initialize plugin manager", err)
	}
	return manager, nil
}

func (r *request) pluginInstaller() (*plugins.Installer, error) {
	installer, err := plugins.NewInstaller(plugins.NewSystemGit(), r.server.log)
	if err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to initialize plugin installer", err)
	}
	return installer, nil
}

// anyInstaller is nil when there is no installer: the listings go on without.
func (r *request) anyInstaller() *plugins.Installer {
	installer, err := plugins.NewInstaller(plugins.NewSystemGit(), r.server.log)
	if err != nil {
		r.server.log.Warnf("Failed to create plugin installer: %s", err)
		return nil
	}
	return installer
}

func (r *request) claudeCLI() (*plugins.CLI, error) {
	cli, err := plugins.NewCLI(r.server.log)
	if err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR",
			"claude CLI is not installed or not on PATH", err)
	}
	return cli, nil
}

func installedPlugin(manager *plugins.Manager, id plugins.ID) (*plugins.Info, error) {
	if p := manager.Get(id); p != nil {
		return p, nil
	}
	return nil, notFound("Plugin '" + id.String() + "' not found")
}

// queryPlugin is the plugin ?plugin_id= names, installed.
func (r *request) queryPlugin() (*plugins.Manager, *plugins.Info, string, error) {
	raw, ok := r.param("plugin_id")
	if !ok {
		return nil, nil, "", statusError(http.StatusUnprocessableEntity)
	}
	id, err := pluginID(raw)
	if err != nil {
		return nil, nil, "", err
	}
	manager, err := r.pluginManager()
	if err != nil {
		return nil, nil, "", err
	}
	p, err := installedPlugin(manager, id)
	return manager, p, raw, err
}

// ── views ───────────────────────────────────────────────────────────────────

type authorView struct {
	Name  string  `json:"name"`
	Email *string `json:"email,omitempty"`
	URL   *string `json:"url,omitempty"`
}

func authorOf(a plugins.Author) *authorView { return &authorView{a.Name, a.Email, a.URL} }

type sourceInfoView struct {
	Label        string  `json:"label"`
	URL          *string `json:"url,omitempty"`
	IsGitHub     bool    `json:"is_github"`
	CanReinstall bool    `json:"can_reinstall"`
}

type scopeView struct {
	Scope       string `json:"scope"`
	FolderPath  string `json:"folder_path"`
	Version     string `json:"version"`
	InstalledAt string `json:"installed_at"`
	UpdatedAt   string `json:"updated_at"`
}

type pluginView struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	DisplayScope *string        `json:"display_scope,omitempty"`
	Description  *string        `json:"description"`
	Enabled      bool           `json:"enabled"`
	Source       string         `json:"source"`
	HasSkills    bool           `json:"has_skills"`
	HasHooks     bool           `json:"has_hooks"`
	HasMCP       bool           `json:"has_mcp"`
	Author       *authorView    `json:"author,omitempty"`
	Repository   *string        `json:"repository,omitempty"`
	License      *string        `json:"license,omitempty"`
	Keywords     []string       `json:"keywords,omitzero"`
	SourceInfo   sourceInfoView `json:"source_info"`
	Scopes       []scopeView    `json:"scopes"`
}

// afterParts is path without its first n parts, its separators as written.
func afterParts(path string, n int) string {
	separators := "/"
	if runtime.GOOS == "windows" {
		separators = `/\`
	}
	rest := strings.Trim(path, separators)
	for n > 0 {
		end := strings.IndexAny(rest, separators)
		if end < 0 {
			return ""
		}
		if rest[:end] != "." {
			n--
		}
		rest = strings.TrimLeft(rest[end:], separators)
	}
	return rest
}

// shortFolder is a folder as the answers name it: under ~, else its last three
// parts.
func shortFolder(path string) string {
	split := func(p string) []string {
		return strings.FieldsFunc(p, func(c rune) bool { return c < 0x80 && os.IsPathSeparator(byte(c)) })
	}
	parts := slices.DeleteFunc(split(path), func(p string) bool { return p == "." })
	if home := paths.Home(); home != "" {
		under := slices.DeleteFunc(split(home), func(p string) bool { return p == "." })
		if len(parts) >= len(under) && slices.Equal(parts[:len(under)], under) &&
			strings.HasPrefix(path, "/") == strings.HasPrefix(home, "/") {
			return "~" + string(os.PathSeparator) + afterParts(path, len(under))
		}
	}
	if runtime.GOOS == "windows" && len(parts) > 0 && strings.HasSuffix(parts[0], ":") {
		parts = parts[1:]
	}
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == ".." })
	if len(parts) == 0 {
		return "…"
	}
	return "…/" + strings.Join(parts[max(len(parts)-3, 0):], "/")
}

// webHost is the host of a URL, "" when it has none.
func webHost(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// sourceInfo says where a plugin's source can be read.
func sourceInfo(p *plugins.Info, installer *plugins.Installer) sourceInfoView {
	var resolved *git.ResolvedRemoteSource
	if p.Repository != nil {
		if r, err := git.ResolveRemoteSource(strings.TrimSpace(*p.Repository)); err == nil {
			resolved = &r
		}
	}
	var repository, marketplace string
	if resolved != nil {
		repository = strings.TrimRight(resolved.SourceURL, "/")
		for strings.HasSuffix(repository, ".git") {
			repository = strings.TrimSuffix(repository, ".git")
		}
	}
	if installer != nil {
		marketplace = installer.RepositoryURL(p.ID)
	}
	address := cmp.Or(repository, marketplace)
	if address == "" {
		switch s := p.ID.Source; {
		case s == "claude-plugins-official":
			address = "https://github.com/anthropics/claude-plugins-official"
		case strings.HasPrefix(s, "http://"), strings.HasPrefix(s, "https://"):
			address = s
		}
	}
	out := sourceInfoView{CanReinstall: installer != nil && installer.CanReinstall(p.ID)}
	if address != "" {
		out.URL = &address
	}
	if resolved != nil {
		out.IsGitHub = resolved.SourceType == git.SourceGithub
	} else {
		out.IsGitHub = webHost(address) == "github.com"
	}
	switch host := webHost(address); {
	case resolved == nil && marketplace != "":
		out.Label = p.Source.String()
	case resolved != nil:
		out.Label = resolved.Source
	case host != "":
		for strings.HasPrefix(host, "www.") {
			host = host[4:]
		}
		out.Label = host
	default:
		out.Label = p.Source.String()
	}
	return out
}

func viewPlugin(p *plugins.Info, installer *plugins.Installer) pluginView {
	v := pluginView{
		ID: p.ID.String(), Name: p.DisplayName, Version: p.Version, Description: p.Description, Enabled: p.Enabled,
		Source: p.Source.String(), HasSkills: p.HasSkills(), HasHooks: p.HasHooks(), HasMCP: p.HasMCP(),
		Repository: p.Repository, License: p.License, Keywords: p.Keywords, SourceInfo: sourceInfo(p, installer),
		Scopes: []scopeView{},
	}
	if p.Author != nil {
		v.Author = authorOf(*p.Author)
	}
	if len(p.Scopes) > 0 {
		first := scopeName(p.Scopes[0].Scope)
		v.DisplayScope, v.Version = &first, p.Scopes[0].Version
	}
	for _, s := range p.Scopes {
		v.Scopes = append(v.Scopes, scopeView{scopeName(s.Scope), shortFolder(s.InstallPath), s.Version, s.InstalledAt, s.LastUpdated})
	}
	return v
}

// ── list, toggle, lifecycle ─────────────────────────────────────────────────

func listPlugins(r *request) (any, error) {
	manager, err := r.pluginManager()
	if err != nil {
		return nil, err
	}
	installer := r.anyInstaller()
	out := []pluginView{}
	for _, p := range manager.Plugins {
		out = append(out, viewPlugin(p, installer))
	}
	slices.SortStableFunc(out, func(a, b pluginView) int { return cmp.Compare(a.Name, b.Name) })
	return struct {
		Plugins []pluginView `json:"plugins"`
	}{out}, nil
}

func togglePlugin(verb, code string, run func(*plugins.Manager, plugins.ID, plugins.InstallScope) error) handler {
	return func(r *request) (any, error) {
		raw, ok := r.param("plugin_id")
		if !ok {
			return nil, statusError(http.StatusUnprocessableEntity)
		}
		id, err := pluginID(raw)
		if err != nil {
			return nil, err
		}
		var scope plugins.InstallScope // empty: claude picks
		if s := r.optional("scope"); s != nil {
			if scope, err = r.installScope(*s); err != nil {
				return nil, err
			}
		}
		manager, err := r.pluginManager()
		if err != nil {
			return nil, err
		}
		installer := r.anyInstaller()
		if err := run(manager, id, scope); err != nil {
			return nil, r.pluginFailure(http.StatusInternalServerError, code, "Failed to "+verb+" plugin", err)
		}
		p, err := installedPlugin(manager, id)
		if err != nil {
			return nil, err
		}
		return viewPlugin(p, installer), nil
	}
}

// defaultedBody reads a body whose named members may be left out but, unlike an
// Option, may not be null.
func (r *request) defaultedBody(t *jsonc.Type, names ...string) (*jsonc.Object, error) {
	body, err := r.decode(t)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if v, ok := body.Get(name); ok && v == nil {
			return nil, errData
		}
	}
	return body, nil
}

var (
	installType = defaulted("CCPluginInstallRequest", field("plugin_id", jsonString), field("scope", optString))
	removeType  = defaulted("CCPluginUninstallRequest", field("plugin_id", jsonString), field("scope", optString),
		field("keep_data", optBool), field("prune", optBool))
)

// scopeOr is the body's scope, global when it was left out.
func (r *request) scopeOr(body *jsonc.Object) (plugins.InstallScope, error) {
	name := "global"
	if s := strPtr(body, "scope"); s != nil {
		name = *s
	}
	return r.installScope(name)
}

// namedPlugin is the scope and id of a lifecycle body.
func (r *request) namedPlugin(body *jsonc.Object) (plugins.ID, plugins.InstallScope, error) {
	scope, err := r.scopeOr(body)
	if err != nil {
		return plugins.ID{}, "", err
	}
	id, err := pluginID(str(body, "plugin_id"))
	return id, scope, err
}

type outcome struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func installPlugin(r *request) (any, error) {
	body, err := r.defaultedBody(installType, "scope")
	if err != nil {
		return nil, err
	}
	id, scope, err := r.namedPlugin(body)
	if err != nil {
		return nil, err
	}
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	out, err := r.applyPlugins(installer, plugins.Request{Op: plugins.OpInstall, ID: id, Scope: scope})
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_INSTALL_FAILED", "Failed to install plugin", err)
	}
	return outcome{true, withNotes("Plugin '"+str(body, "plugin_id")+"' installed successfully (version: "+out.Info.Version+")", out.Notes)}, nil
}

func updatePlugin(r *request) (any, error) {
	body, err := r.defaultedBody(installType, "scope")
	if err != nil {
		return nil, err
	}
	id, scope, err := r.namedPlugin(body)
	if err != nil {
		return nil, err
	}
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	out, err := r.applyPlugins(installer, plugins.Request{Op: plugins.OpUpdate, ID: id, Scope: scope})
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_UPDATE_FAILED", "Failed to update plugin", err)
	}
	return struct {
		outcome
		RestartRequired bool `json:"restart_required"`
	}{outcome{true, withNotes("Plugin '"+str(body, "plugin_id")+"' updated successfully (version: "+out.Info.Version+")", out.Notes)}, true}, nil
}

func uninstallPlugin(r *request) (any, error) {
	body, err := r.defaultedBody(removeType, "scope", "keep_data", "prune")
	if err != nil {
		return nil, err
	}
	id, scope, err := r.namedPlugin(body)
	if err != nil {
		return nil, err
	}
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	keep, prune := boolPtr(body, "keep_data"), boolPtr(body, "prune")
	if err := installer.Uninstall(id, scope, keep != nil && *keep, prune != nil && *prune); err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_UNINSTALL_FAILED", "Failed to uninstall plugin", err)
	}
	return outcome{true, "Plugin '" + str(body, "plugin_id") + "' uninstalled successfully"}, nil
}

// ── detail ──────────────────────────────────────────────────────────────────

type manifestView struct {
	Name        string      `json:"name"`
	Version     *string     `json:"version,omitempty"`
	Description string      `json:"description"`
	Author      *authorView `json:"author,omitempty"`
	Homepage    *string     `json:"homepage,omitempty"`
	Repository  *string     `json:"repository,omitempty"`
	License     *string     `json:"license,omitempty"`
	Keywords    []string    `json:"keywords,omitzero"`
	Logo        *string     `json:"logo,omitempty"`
	Skills      []string    `json:"skills,omitzero"`
	Agents      []string    `json:"agents,omitzero"`
	Commands    []string    `json:"commands,omitzero"`
}

type hookView struct {
	Type    string  `json:"action_type"`
	Command *string `json:"command,omitempty"`
	Timeout *uint32 `json:"timeout,omitempty"`
}

type matcherView struct {
	Matcher *string    `json:"matcher,omitempty"`
	Hooks   []hookView `json:"hooks"`
}

type eventView struct {
	Event    string        `json:"event"`
	Matchers []matcherView `json:"matchers"`
}

type hooksView struct {
	Hooks []eventView `json:"hooks"`
}

type serverView struct {
	Name    string            `json:"name"`
	Type    string            `json:"transport_type"`
	Command *string           `json:"command,omitempty"`
	Args    []string          `json:"args,omitzero"`
	URL     *string           `json:"url,omitempty"`
	Env     map[string]string `json:"env,omitzero"`
	Headers map[string]string `json:"headers,omitzero"`
	Note    *string           `json:"note,omitempty"`
}

type serversView struct {
	Servers []serverView `json:"servers"`
}

type providedSkill struct {
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
}

// The Rust build lists events and servers in random (HashMap) order; here they
// are sorted.
func hooksOf(events map[string][]plugins.HookDefinition) *hooksView {
	out := &hooksView{Hooks: []eventView{}}
	for event, definitions := range events {
		e := eventView{event, []matcherView{}}
		for _, d := range definitions {
			m := matcherView{d.Matcher, []hookView{}}
			for _, a := range d.Hooks {
				m.Hooks = append(m.Hooks, hookView{a.Type, a.Command, a.Timeout})
			}
			e.Matchers = append(e.Matchers, m)
		}
		out.Hooks = append(out.Hooks, e)
	}
	slices.SortFunc(out.Hooks, func(a, b eventView) int { return cmp.Compare(a.Event, b.Event) })
	return out
}

func serversOf(servers map[string]plugins.McpServer) *serversView {
	out := &serversView{Servers: []serverView{}}
	for name, s := range servers {
		out.Servers = append(out.Servers, serverView{name, s.Type, s.Command, s.Args, s.URL, s.Env, s.Headers, s.Note})
	}
	slices.SortFunc(out.Servers, func(a, b serverView) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// providedSkills lists the skill directories of a plugin, one per name.
func providedSkills(p *plugins.Info) []providedSkill {
	out := []providedSkill{}
	seen := map[string]bool{}
	for _, dir := range p.AllSkillsDirs() {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			path := paths.Join(dir, e.Name())
			if info, err := os.Stat(path); err != nil || !info.IsDir() || seen[e.Name()] || !utf8Name(e.Name()) {
				continue
			}
			seen[e.Name()] = true
			found := providedSkill{Name: e.Name()}
			if s, err := skill.Parse(path); err == nil {
				found.Description = &s.Description
			}
			out = append(out, found)
		}
	}
	slices.SortFunc(out, func(a, b providedSkill) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func utf8Name(name string) bool { return validUTF8([]byte(name)) == nil }

func pluginDetail(r *request) (any, error) {
	_, p, _, err := r.queryPlugin()
	if err != nil {
		return nil, err
	}
	var manifest *manifestView
	m, err := p.ReadManifest()
	if err != nil {
		r.server.log.Warnf("Failed to read manifest for %s: %s", p.ID, err)
	} else if m != nil {
		manifest = &manifestView{m.Name, m.Version, m.Description, nil, m.Homepage, m.Repository, m.License,
			m.Keywords, m.Logo, m.Skills, m.Agents, m.Commands}
		if !m.Author.IsEmpty() {
			manifest.Author = authorOf(m.Author)
		}
	}
	var hooks *hooksView
	if events, err := p.ReadHooks(); err != nil {
		r.server.log.Warnf("Failed to read hooks for %s: %s", p.ID, err)
	} else if events != nil {
		hooks = hooksOf(events)
	}
	var servers *serversView
	if found, err := p.ReadMCPConfig(r.server.log); err != nil {
		r.server.log.Warnf("Failed to read MCP config for %s: %s", p.ID, err)
	} else if found != nil {
		servers = serversOf(found)
	}
	return struct {
		pluginView
		Manifest  *manifestView   `json:"manifest,omitempty"`
		Hooks     *hooksView      `json:"hooks,omitempty"`
		MCPConfig *serversView    `json:"mcp_config,omitempty"`
		Skills    []providedSkill `json:"provided_skills"`
	}{viewPlugin(p, r.anyInstaller()), manifest, hooks, servers, providedSkills(p)}, nil
}

// ── user config ─────────────────────────────────────────────────────────────

type configView struct {
	PluginID string  `json:"plugin_id"`
	Config   *string `json:"config,omitempty"`
	Schema   *string `json:"schema,omitempty"`
}

// text is a JSON value as one string, nil when it cannot be written.
func jsonText(v any) *string {
	data, err := encode(v)
	if err != nil {
		return nil
	}
	s := string(data)
	return &s
}

// configOf is the plugin's stored config and the schema its manifest declares.
func configOf(manager *plugins.Manager, p *plugins.Info, raw string) configView {
	v := configView{PluginID: raw}
	if config, ok := manager.Settings.Config(p.ID); ok {
		v.Config = jsonText(config)
	}
	if m, err := p.ReadManifest(); err == nil && m != nil && m.UserConfig != nil {
		v.Schema = jsonText(m.UserConfig)
	}
	return v
}

func getPluginConfig(r *request) (any, error) {
	manager, p, raw, err := r.queryPlugin()
	if err != nil {
		return nil, err
	}
	return configOf(manager, p, raw), nil
}

func removePluginConfig(r *request) (any, error) {
	manager, p, raw, err := r.queryPlugin()
	if err != nil {
		return nil, err
	}
	if err := manager.RemoveConfig(p.ID); err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to remove plugin config", err)
	}
	v := configOf(manager, p, raw)
	v.Config = nil
	return v, nil
}

func setPluginConfig(r *request) (any, error) {
	body, err := r.decode(object("CCPluginUpdateConfigRequest", field("plugin_id", jsonString), field("config", jsonString)))
	if err != nil {
		return nil, err
	}
	raw := str(body, "plugin_id")
	id, err := pluginID(raw)
	if err != nil {
		return nil, err
	}
	manager, err := r.pluginManager()
	if err != nil {
		return nil, err
	}
	p, err := installedPlugin(manager, id)
	if err != nil {
		return nil, err
	}
	config, err := jsonc.Decode([]byte(str(body, "config")), nil)
	if err != nil {
		return nil, badRequest("Invalid JSON config: " + err.Error())
	}
	if _, ok := config.(*jsonc.Object); !ok {
		return nil, badRequest("Config must be a JSON object")
	}
	if err := manager.SetConfig(id, config); err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to save plugin config", err)
	}
	return configOf(manager, p, raw), nil
}

// ── open ────────────────────────────────────────────────────────────────────

// installPath is where the plugin is for scope, its first install when none is
// asked for.
func (r *request) installPath(p *plugins.Info, scope *string) (string, error) {
	if scope == nil {
		if len(p.Scopes) > 0 {
			return p.Scopes[0].InstallPath, nil
		}
		return p.InstallPath, nil
	}
	wanted, err := r.installScope(*scope)
	if err != nil {
		return "", err
	}
	for _, s := range p.Scopes {
		if scopeName(s.Scope) == string(wanted) {
			return s.InstallPath, nil
		}
	}
	return "", badRequest("Plugin '" + p.ID.String() + "' is not installed for scope '" + *scope + "'")
}

// openFolder hands a folder to the desktop, as the Rust `open` crate does.
func openFolder(path string) error {
	launchers := [][]string{{"xdg-open"}, {"gio", "open"}, {"gnome-open"}, {"kde-open"}}
	switch runtime.GOOS {
	case "darwin":
		launchers = [][]string{{"/usr/bin/open"}}
	case "windows":
		launchers = [][]string{{"explorer"}}
	}
	var err error
	for _, launcher := range launchers {
		err = exec.Command(launcher[0], append(launcher[1:], path)...).Run()
		// Explorer exits 1 even when it opened the folder.
		var exit *exec.ExitError
		if err == nil || runtime.GOOS == "windows" && errors.As(err, &exit) {
			return nil
		}
	}
	return err
}

func openPluginFolder(r *request) (any, error) {
	_, p, _, err := r.queryPlugin()
	if err != nil {
		return nil, err
	}
	path, err := r.installPath(p, r.optional("scope"))
	if err != nil {
		return nil, err
	}
	if err := openFolder(path); err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to open plugin folder", err)
	}
	return noContent{}, nil
}

// skillPath is the SKILL.md, else the directory, of a plugin's skill.
func skillPath(p *plugins.Info, root, name string) (string, bool) {
	dirs := []string{paths.Join(root, "skills"), paths.Join(root, ".claude/skills")}
	if m, err := p.ReadManifest(); err == nil && m != nil {
		for _, dir := range m.Skills {
			dirs = append(dirs, paths.Join(root, dir))
		}
	}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			path := paths.Join(dir, e.Name())
			if info, err := os.Stat(path); e.Name() != name || err != nil || !info.IsDir() {
				continue
			}
			file := paths.Join(path, "SKILL.md")
			if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
				return file, true
			}
			return path, true
		}
	}
	return "", false
}

func openPluginSkill(r *request) (any, error) {
	ids := &jsonc.Type{Kind: jsonc.Enum}
	for _, e := range editors {
		ids.Variants = append(ids.Variants, e.id)
	}
	// scope has a default, so it may be left out but not be null.
	t := defaulted("CCPluginOpenSkillInEditorRequest", field("plugin_id", jsonString), field("scope", optString),
		field("skill_name", jsonString), field("editor", ids))
	body, err := r.defaultedBody(t, "scope")
	if err != nil {
		return nil, err
	}
	id, err := pluginID(str(body, "plugin_id"))
	if err != nil {
		return nil, err
	}
	manager, err := r.pluginManager()
	if err != nil {
		return nil, err
	}
	p, err := installedPlugin(manager, id)
	if err != nil {
		return nil, err
	}
	scope := "global"
	if s := strPtr(body, "scope"); s != nil {
		scope = *s
	}
	root, err := r.installPath(p, &scope)
	if err != nil {
		return nil, err
	}
	name := str(body, "skill_name")
	path, ok := skillPath(p, root, name)
	if !ok {
		return nil, notFound("Skill '" + name + "' not found in plugin '" + p.ID.String() + "' for scope '" + scope + "'")
	}
	editor := editors[slices.IndexFunc(editors, func(e editor) bool { return e.id == str(body, "editor") })]
	cmd := exec.Command(editor.command, path)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	if err := cmd.Start(); err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to open plugin skill in editor", err)
	}
	go cmd.Wait()
	return noContent{}, nil
}

// ── catalog ─────────────────────────────────────────────────────────────────

type marketPlugin struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Version         string   `json:"version"`
	Author          string   `json:"author"`
	Marketplace     string   `json:"marketplace"`
	GitHubURL       string   `json:"github_url"`
	Installs        int64    `json:"installs"`
	Installed       bool     `json:"installed"`
	InstalledScopes []string `json:"installed_scopes"`
	Enabled         *bool    `json:"enabled,omitempty"`
	Category        *string  `json:"category,omitempty"`
	HasMCP          bool     `json:"has_mcp"`
	HasSkills       bool     `json:"has_skills"`
	HasHooks        bool     `json:"has_hooks"`
}

func pluginMarket(r *request) (any, error) {
	registry, err := plugins.NewRegistry(plugins.DefaultDiscoveryConfig(), r.server.log)
	if err != nil {
		return nil, r.pluginFailure(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to create plugin registry", err)
	}
	manager, err := plugins.NewManager(r.server.log)
	if err != nil {
		manager = nil
	}
	system := plugins.NewSystemGit()
	out := []marketPlugin{}
	for _, p := range registry.All() {
		v := marketPlugin{
			ID: p.ID, Name: p.Name, Description: p.Description, Version: p.DisplayVersion(), Author: p.DisplayAuthor(system),
			Marketplace: p.Marketplace, GitHubURL: p.GitHubURL(system), Installed: p.Installed, InstalledScopes: []string{},
			Enabled: p.Enabled, Category: p.Category, HasMCP: p.HasMCP, HasSkills: p.HasSkills, HasHooks: p.HasHooks,
		}
		if p.InstallCount != nil {
			v.Installs = int64(*p.InstallCount)
		}
		if id, err := plugins.ParseID(p.ID); p.Installed && err == nil && manager != nil {
			if found := manager.Get(id); found != nil {
				for _, s := range found.Scopes {
					v.InstalledScopes = append(v.InstalledScopes, scopeName(s.Scope))
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// marketUpdateTimeout is how long a refresh of every marketplace may take.
var marketUpdateTimeout = 300 * time.Second

func updatePluginMarket(r *request) (any, error) {
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	installer.Token = func(source string) string { return r.sourceAuth().token(source) }
	type refreshed struct {
		names []string
		err   error
	}
	done := make(chan refreshed, 1)
	go func() {
		names, err := installer.UpdateMarketplaces()
		done <- refreshed{names, err}
	}()
	select {
	case got := <-done:
		if got.err != nil {
			return nil, r.pluginFailure(http.StatusBadGateway, "PLUGIN_MARKET_UPDATE_FAILED",
				"Failed to update plugin marketplaces", got.err)
		}
		return struct {
			Success bool `json:"success"`
			Updated int  `json:"updated_count"`
		}{true, len(got.names)}, nil
	case <-time.After(marketUpdateTimeout):
		return nil, fail(http.StatusGatewayTimeout, "PLUGIN_MARKET_UPDATE_TIMEOUT",
			"Timed out while updating plugin marketplaces")
	}
}

// ── marketplaces ────────────────────────────────────────────────────────────

type marketplaceView struct {
	Name   string `json:"name"`
	Source struct {
		Kind string  `json:"kind"`
		Repo *string `json:"repo,omitempty"`
		URL  *string `json:"url,omitempty"`
		Path *string `json:"path,omitempty"`
	} `json:"source"`
	InstallLocation string `json:"install_location"`
}

func viewMarketplace(m plugins.Marketplace) marketplaceView {
	v := marketplaceView{Name: m.Name, InstallLocation: m.InstallLocation}
	value := m.Source.Value
	switch v.Source.Kind = m.Source.Kind; m.Source.Kind {
	case "github":
		v.Source.Repo = &value
	case "directory":
		v.Source.Kind, v.Source.Path = "local", &value
	default:
		v.Source.URL = &value
	}
	return v
}

type marketplaceOutcome struct {
	outcome
	Marketplace *marketplaceView `json:"marketplace,omitempty"`
}

func listMarketplaces(r *request) (any, error) {
	cli, err := r.claudeCLI()
	if err != nil {
		return nil, err
	}
	entries, err := cli.MarketplaceList()
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadGateway, "PLUGIN_MARKETPLACE_LIST_FAILED", "Failed to list marketplaces", err)
	}
	out := []marketplaceView{}
	for _, m := range entries {
		out = append(out, viewMarketplace(m))
	}
	return struct {
		Marketplaces []marketplaceView `json:"marketplaces"`
	}{out}, nil
}

func addMarketplace(r *request) (any, error) {
	t := defaulted("CCMarketplaceAddRequest", field("source", jsonString), field("scope", optString), field("sparse", optStrings))
	body, err := r.defaultedBody(t, "scope", "sparse")
	if err != nil {
		return nil, err
	}
	scope, err := r.scopeOr(body)
	if err != nil {
		return nil, err
	}
	if _, err := r.claudeCLI(); err != nil {
		return nil, err
	}
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	source := str(body, "source")
	out, err := r.applyPlugins(installer, plugins.Request{Op: plugins.OpAdd, Source: source, Scope: scope, Sparse: strList(body, "sparse")})
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_MARKETPLACE_ADD_FAILED",
			"Failed to add marketplace '"+source+"'", err)
	}
	v := viewMarketplace(out.Marketplace)
	return marketplaceOutcome{outcome{true, withNotes("Added marketplace '"+out.Marketplace.Name+"'", out.Notes)}, &v}, nil
}

func removeMarketplace(r *request) (any, error) {
	cli, err := r.claudeCLI()
	if err != nil {
		return nil, err
	}
	name := r.params["name"]
	if err := cli.MarketplaceRemove(name); err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_MARKETPLACE_REMOVE_FAILED",
			"Failed to remove marketplace '"+name+"'", err)
	}
	return marketplaceOutcome{outcome: outcome{true, "Removed marketplace '" + name + "'"}}, nil
}

func updateMarketplace(r *request) (any, error) {
	cli, err := r.claudeCLI()
	if err != nil {
		return nil, err
	}
	entries, err := cli.MarketplaceList()
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadGateway, "PLUGIN_MARKETPLACE_UPDATE_FAILED",
			"Failed to validate marketplace existence", err)
	}
	name := r.params["name"]
	if !slices.ContainsFunc(entries, func(m plugins.Marketplace) bool { return m.Name == name }) {
		return nil, fail(http.StatusNotFound, "PLUGIN_MARKETPLACE_NOT_FOUND", "Marketplace '"+name+"' not found")
	}
	installer, err := r.pluginInstaller()
	if err != nil {
		return nil, err
	}
	// claude is given no name, so all are refreshed, as the Rust build does.
	out, err := r.applyPlugins(installer, plugins.Request{Op: plugins.OpRefresh, Target: name})
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadGateway, "PLUGIN_MARKETPLACE_UPDATE_FAILED",
			"Failed to update marketplace '"+name+"'", err)
	}
	return marketplaceOutcome{outcome: outcome{true, withNotes("Updated marketplace '"+name+"'", out.Notes)}}, nil
}

// ── prune, validate, status ─────────────────────────────────────────────────

func prunePlugins(r *request) (any, error) {
	t := defaulted("CCPluginPruneRequest", field("scope", optString), field("dry_run", optBool))
	body, err := r.defaultedBody(t, "scope", "dry_run")
	if err != nil {
		return nil, err
	}
	scope, err := r.scopeOr(body)
	if err != nil {
		return nil, err
	}
	cli, err := r.claudeCLI()
	if err != nil {
		return nil, err
	}
	dry := boolPtr(body, "dry_run")
	summary, err := cli.PluginPrune(scope, dry != nil && *dry)
	if err != nil {
		return nil, r.pluginFailure(http.StatusBadGateway, "PLUGIN_PRUNE_FAILED", "Failed to prune plugins", err)
	}
	return struct {
		Success bool   `json:"success"`
		Summary string `json:"summary"`
	}{true, summary}, nil
}

func validatePlugin(r *request) (any, error) {
	body, err := r.decode(object("CCPluginValidateRequest", field("path", jsonString)))
	if err != nil {
		return nil, err
	}
	cli, err := r.claudeCLI()
	if err != nil {
		return nil, err
	}
	if err := cli.PluginValidate(str(body, "path")); err != nil {
		return nil, r.pluginFailure(http.StatusBadRequest, "PLUGIN_VALIDATE_FAILED", "Plugin validation failed for manifest", err)
	}
	return outcome{true, "Manifest is valid"}, nil
}

func claudeStatus(r *request) (any, error) {
	type status struct {
		Installed bool    `json:"installed"`
		Version   *string `json:"version,omitempty"`
		Path      *string `json:"path,omitempty"`
		Error     *string `json:"error,omitempty"`
	}
	cli, err := plugins.NewCLI(r.server.log)
	if err != nil {
		message := err.Error()
		return status{Error: &message}, nil
	}
	path := "REDACTED"
	out := status{Installed: true, Path: &path}
	if version, err := cli.Version(); err != nil {
		message := err.Error()
		out.Error = &message
	} else {
		out.Version = &version
	}
	return out, nil
}
