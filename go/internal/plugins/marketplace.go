package plugins

// MarketplaceRegistry reads one marketplace checkout and materializes its plugins, from the
// checkout or from the plugin's own repository.

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

const officialMarketplaceRepo = "https://github.com/anthropics/claude-plugins-official.git"

// MarketplaceRegistry is one marketplace.
type MarketplaceRegistry struct {
	path     string
	subdirs  []string
	upstream string // "" when it cannot be cloned again
	git      Git
	log      output.Log
	client   *http.Client // raw manifests
	download *http.Client // archives
}

// NewMarketplaceRegistry reads the marketplace checked out at path.
func NewMarketplaceRegistry(path string, subdirs []string, upstream string, git Git, log output.Log) *MarketplaceRegistry {
	return &MarketplaceRegistry{path, subdirs, upstream, git, log, httpClient(60 * time.Second), httpClient(120 * time.Second)}
}

// NewOfficialRegistry is claude-plugins-official.
func NewOfficialRegistry(git Git, log output.Log) (*MarketplaceRegistry, error) {
	home := userHome()
	if home == "" {
		return nil, errors.New("Cannot find home directory")
	}
	return NewMarketplaceRegistry(paths.Join(home, ".claude/plugins/marketplaces/"+officialMarketplace),
		[]string{"plugins/", "external_plugins/"}, officialMarketplaceRepo, git, log), nil
}

// ── Repository helpers ──

// resolvePluginDir returns the first candidate that holds a manifest; "" is the
// workspace itself.
func resolvePluginDir(workspace string, candidates []string) string {
	for _, candidate := range candidates {
		dir := workspace
		if candidate != "" {
			dir = paths.Join(workspace, candidate)
		}
		if findManifest(dir) != "" {
			return dir
		}
	}
	return ""
}

func subdirs(root string) []string {
	entries, _ := os.ReadDir(root)
	var out []string
	for _, e := range entries {
		if path := paths.Join(root, e.Name()); paths.IsDir(path) {
			out = append(out, path)
		}
	}
	return out
}

// resolveWrapped also looks one level down, past an archive's top directory.
func resolveWrapped(workspace string, candidates []string) string {
	if dir := resolvePluginDir(workspace, candidates); dir != "" {
		return dir
	}
	for _, sub := range subdirs(workspace) {
		if dir := resolvePluginDir(sub, candidates); dir != "" {
			return dir
		}
	}
	return ""
}

func remoteCandidates(name string) []string { return []string{"", name} }

func (c *MarketplaceRegistry) archiveURLs(url, revision string) []string {
	url = normalizeRepositoryURL(c.git, url)
	if !strings.Contains(url, "github.com") {
		return []string{url}
	}
	clean := trimRepo(url)
	if revision != "" {
		return []string{clean + "/tarball/" + revision}
	}
	return []string{clean + "/tarball/refs/heads/main", clean + "/tarball/refs/heads/master"}
}

func (c *MarketplaceRegistry) extractArchive(url, target, revision string) (commit string, err error) {
	for _, tarball := range c.archiveURLs(url, revision) {
		commit, err = downloadAndExtract(c.download, tarball, target)
		if err == nil {
			return commit, nil
		}
		err = fmt.Errorf("Failed to download repository archive from %s: %s", tarball, err)
	}
	return "", err
}

func manifestPaths(candidates []string) []string {
	var out []string
	for _, prefix := range candidates {
		for _, name := range manifestCandidates {
			if prefix != "" {
				name = prefix + "/" + name
			}
			out = append(out, name)
		}
	}
	return out
}

func (c *MarketplaceRegistry) fetchManifest(url string) *Manifest {
	response, err := get(c.client, url)
	if err != nil {
		c.log.Debugf("Failed to fetch manifest from %s: %s", url, err)
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		c.log.Debugf("Manifest fetch returned %s for %s", response.Status, url)
		return nil
	}
	data, err := io.ReadAll(response.Body)
	if err == nil {
		var m *Manifest
		if m, err = parseManifest(data); err == nil {
			return m
		}
	}
	c.log.Debugf("Failed to parse manifest from %s: %s", url, err)
	return nil
}

func (c *MarketplaceRegistry) fetchRawManifest(url string, candidates []string) *Manifest {
	owner, repo, ok := githubOwnerRepo(c.git, url)
	if !ok {
		return nil
	}
	for _, branch := range []string{"main", "master"} {
		for _, path := range manifestPaths(candidates) {
			raw := "https://raw.githubusercontent.com/" + owner + "/" + repo + "/" + branch + "/" + path
			if m := c.fetchManifest(raw); m != nil {
				return m
			}
		}
	}
	return nil
}

// requireManifest reads the manifest a plugin directory must have.
func requireManifest(dir string) (*Manifest, error) {
	path := findManifest(dir)
	if path == "" {
		return nil, fmt.Errorf("plugin.json not found in %s", jsonc.Quote(paths.Native(dir)))
	}
	data, err := readText(path)
	if err != nil {
		return nil, err
	}
	m, err := parseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse plugin.json: %s", err)
	}
	return m, nil
}

// copyDir copies src into dst, following links and leaving .git out.
func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o777); err != nil {
		return osError(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return osError(err)
	}
	for _, e := range entries {
		from, to := paths.Join(src, e.Name()), paths.Join(dst, e.Name())
		switch {
		case paths.IsDir(from):
			if e.Name() == ".git" {
				continue
			}
			err = copyDir(from, to)
		default:
			err = copyFile(from, to)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return osError(err)
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return osError(err)
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return osError(err)
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Chmod(info.Mode().Perm()), out.Close()); err != nil {
		return osError(err)
	}
	return nil
}

// ── Entries ──

// entry is a marketplace.json definition, or a bare directory of the checkout.
type entry struct {
	def *MarketplacePlugin
	dir string
}

func (c *MarketplaceRegistry) find(name string) (entry, error) {
	path := paths.Join(c.path, ".claude-plugin/marketplace.json")
	if !paths.Exists(path) {
		return entry{}, fmt.Errorf("Marketplace configuration not found at %s", jsonc.Quote(paths.Native(path)))
	}
	data, err := readText(path)
	if err != nil {
		return entry{}, err
	}
	config, err := parseMarketplace(data, c.log)
	if err != nil {
		return entry{}, err
	}
	if i := slices.IndexFunc(config.Plugins, func(p MarketplacePlugin) bool { return p.Name == name }); i >= 0 {
		return entry{def: &config.Plugins[i]}, nil
	}
	for _, sub := range c.subdirs {
		if dir := paths.Join(paths.Join(c.path, sub), name); paths.Exists(dir) {
			return entry{dir: dir}, nil
		}
	}
	return entry{}, nil
}

func (c *MarketplaceRegistry) localDir(path string) string {
	return paths.Join(c.path, stripDotSlash(path))
}

// remote is the repository a plugin comes from and where in it to look.
func (c *MarketplaceRegistry) remote(p MarketplacePlugin) (url string, candidates []string, ok bool) {
	switch s := p.Source; s.Kind {
	case "local":
		repo, subdir, ok := localFallback(c.git, p)
		return repo, []string{subdir}, ok
	case "url", "github":
		return normalizeRepositoryURL(c.git, s.Location), remoteCandidates(p.Name), true
	case "git-subdir":
		return normalizeRepositoryURL(c.git, s.Location), []string{strings.Trim(s.Subdir, "/")}, true
	}
	return "", nil, false
}

func npmUnsupported(p MarketplacePlugin) error {
	return fmt.Errorf("NPM package source not yet supported: %s", p.Source.Location)
}

func (c *MarketplaceRegistry) manifestOf(p MarketplacePlugin) (*Manifest, error) {
	switch p.Source.Kind {
	case "local":
		if dir := c.localDir(p.Source.Location); paths.Exists(dir) {
			path := findManifest(dir)
			if path == "" {
				return manifestFromEntry(c.git, p), nil
			}
			data, err := readText(path)
			if err != nil {
				return nil, err
			}
			return parseManifest(data)
		}
	case "npm":
		return nil, npmUnsupported(p)
	}
	url, candidates, ok := c.remote(p)
	if !ok {
		return nil, fmt.Errorf("plugin.json not found for local plugin: %s", p.Name)
	}
	if m := c.fetchRawManifest(url, candidates); m != nil {
		return m, nil
	}
	temp, err := os.MkdirTemp("", "aghub-plugin-manifest-")
	if err != nil {
		return nil, wrap(osError(err), "Failed to create temporary directory")
	}
	defer os.RemoveAll(temp)
	if _, err := c.extractArchive(url, temp, ""); err != nil {
		return nil, fmt.Errorf("Failed to download remote plugin manifest: %s", err)
	}
	dir := resolveWrapped(temp, candidates)
	if dir == "" {
		return nil, errors.New("plugin root not found in remote repository")
	}
	m, err := requireManifest(dir)
	if err != nil {
		return nil, fmt.Errorf("plugin.json not found in remote plugin from '%s': %s", url, err)
	}
	return m, nil
}

// Manifest returns the manifest of a plugin of this marketplace.
func (c *MarketplaceRegistry) Manifest(name string) (*Manifest, error) {
	e, err := c.find(name)
	switch {
	case err != nil:
		return nil, err
	case e.def != nil:
		return c.manifestOf(*e.def)
	case e.dir != "":
		return requireManifest(e.dir)
	}
	return nil, fmt.Errorf("Plugin not found in marketplace: %s", name)
}

// pinned is the revision a source asks for.
func pinned(s CatalogSource) string {
	switch {
	case s.Kind == "local" || s.Kind == "npm":
	case s.SHA != nil:
		return *s.SHA
	case s.Kind != "url" && s.Ref != nil:
		return *s.Ref
	}
	return ""
}

func (c *MarketplaceRegistry) installRemote(url, target, label string, candidates []string, missing string, fallback bool, revision string) (string, error) {
	c.log.Debugf("Installing remote plugin from %s to %s", url, jsonc.Quote(paths.Native(target)))
	temp, err := os.MkdirTemp("", "aghub-plugin-temp-"+strings.ReplaceAll(label, "/", "_")+"-")
	if err != nil {
		return "", wrap(osError(err), "Failed to create temporary directory")
	}
	defer os.RemoveAll(temp)
	commit, err := c.extractArchive(url, temp, revision)
	if err != nil {
		return "", err
	}
	source := resolveWrapped(temp, candidates)
	if source == "" && fallback {
		if i := slices.IndexFunc(subdirs(temp), func(d string) bool { return findManifest(d) != "" }); i >= 0 {
			source = subdirs(temp)[i]
		}
	}
	if source == "" {
		return "", errors.New(missing)
	}
	return commit, copyDir(source, target)
}

func (c *MarketplaceRegistry) installDefinition(p MarketplacePlugin, target string) (string, error) {
	switch p.Source.Kind {
	case "local":
		if dir := c.localDir(p.Source.Location); paths.Exists(dir) {
			var err error
			if findManifest(dir) != "" {
				err = copyDir(dir, target)
			} else {
				err = materialize(c.git, p, dir, target)
			}
			if err != nil {
				return "", err
			}
			return c.pathCommit(p.Source.Location)
		}
	case "npm":
		return "", npmUnsupported(p)
	}
	url, candidates, ok := c.remote(p)
	if !ok {
		return "", fmt.Errorf("Plugin not found in marketplace: %s", p.Name)
	}
	if len(candidates) == 1 && candidates[0] != "" {
		return c.installRemote(url, target, candidates[0], candidates,
			fmt.Sprintf("Subdirectory '%s' not found in remote repository", candidates[0]), false, pinned(p.Source))
	}
	return c.installRemote(url, target, "", remoteCandidates(p.Name),
		fmt.Sprintf("Plugin directory not found in remote repository for '%s'", p.Name), true, pinned(p.Source))
}

// relative is dir inside the checkout.
func (c *MarketplaceRegistry) relative(dir string) string {
	rest, ok := strings.CutPrefix(dir, c.path)
	if !ok {
		return ""
	}
	return strings.TrimLeft(rest, "/"+string(os.PathSeparator))
}

// Install materializes a plugin into target and returns its commit, "" when
// unknown.
func (c *MarketplaceRegistry) Install(name, target string) (string, error) {
	e, err := c.find(name)
	switch {
	case err != nil:
		return "", err
	case e.def != nil:
		return c.installDefinition(*e.def, target)
	case e.dir != "":
		if err := copyDir(e.dir, target); err != nil {
			return "", err
		}
		return c.directoryCommit(e.dir)
	}
	return "", fmt.Errorf("Plugin not found in marketplace: %s", name)
}

func (c *MarketplaceRegistry) directoryCommit(dir string) (string, error) {
	if relative := c.relative(dir); relative != "" {
		return c.pathCommit(relative)
	}
	return c.marketplaceCommit()
}

// LatestVersion returns the version and commit ("" when unknown) a plugin
// would install at; found is false for an unknown plugin.
func (c *MarketplaceRegistry) LatestVersion(name string) (version, commit string, found bool, err error) {
	e, err := c.find(name)
	if err != nil || e.def == nil && e.dir == "" {
		return "", "", false, err
	}
	version = "latest"
	if e.def == nil {
		if m, err := requireManifest(e.dir); err != nil {
			c.log.Debugf("Failed to read manifest at %s: %s", paths.Native(e.dir), err)
		} else if m.Version != nil {
			version = *m.Version
		}
		commit, err = c.directoryCommit(e.dir)
		return version, commit, err == nil, err
	}
	switch s := e.def.Source; {
	case s.Kind == "local":
		commit, err = c.pathCommit(s.Location)
	case s.Kind == "npm":
	case s.SHA != nil:
		commit = *s.SHA
	default:
		commit, err = c.marketplaceCommit()
	}
	if err != nil {
		return "", "", false, err
	}
	if e.def.Version != nil {
		version = *e.def.Version
	} else if m, err := c.manifestOf(*e.def); err != nil {
		c.log.Debugf("Failed to fetch manifest for %s: %s", e.def.Name, err)
	} else if m.Version != nil {
		version = *m.Version
	}
	return version, commit, true, nil
}

// ── Sync ──

// Update pulls the checkout, clones a missing one, or replaces a plain copy by
// a clone of the upstream.
func (c *MarketplaceRegistry) Update() error {
	if !paths.Exists(c.path) {
		return c.clone()
	}
	if isGitRepository(c.path) {
		out, err := gitOutput(c.git, c.path, "Failed to execute git pull", "pull")
		if err == nil && !out.OK {
			err = fmt.Errorf("Git pull failed: %s", out.Stderr)
		}
		if err == nil {
			c.log.Debugf("Marketplace updated successfully")
		}
		return err
	}
	c.log.Debugf("Marketplace at %s is a snapshot, refreshing from upstream clone", jsonc.Quote(paths.Native(c.path)))
	if err := c.replaceSnapshot(); err != nil {
		return err
	}
	c.log.Debugf("Marketplace updated successfully")
	return nil
}

func (c *MarketplaceRegistry) makeParent() (string, error) {
	parent := paths.Parent(c.path)
	if parent == "" {
		return "", fmt.Errorf("Invalid marketplace path: %s", jsonc.Quote(paths.Native(c.path)))
	}
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return "", osError(err)
	}
	return parent, nil
}

func (c *MarketplaceRegistry) clone() error {
	if c.upstream == "" {
		return fmt.Errorf("Marketplace directory not found and no upstream repo is configured: %s", jsonc.Quote(paths.Native(c.path)))
	}
	if _, err := c.makeParent(); err != nil {
		return err
	}
	return gitClone(c.git, c.upstream, c.path, "Failed to execute git clone")
}

func (c *MarketplaceRegistry) remove(what, dir string) {
	if err := os.RemoveAll(dir); err != nil {
		c.log.Warnf("Failed to clean up %s dir %s: %s", what, paths.Native(dir), osError(err))
	}
}

// replaceSnapshot clones beside the copy and swaps, restoring it on failure.
func (c *MarketplaceRegistry) replaceSnapshot() error {
	if c.upstream == "" {
		return errors.New("Marketplace snapshot cannot be refreshed without an upstream repo")
	}
	parent, err := c.makeParent()
	if err != nil {
		return err
	}
	name := c.path[strings.LastIndexAny(c.path, "/"+string(os.PathSeparator))+1:]
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	clone := paths.Join(parent, "."+name+"-clone-"+suffix)
	backup := paths.Join(parent, "."+name+"-backup-"+suffix)
	if err := gitClone(c.git, c.upstream, clone, "Failed to execute git clone for marketplace refresh"); err != nil {
		c.remove("clone", clone)
		return err
	}
	if err := os.Rename(c.path, backup); err != nil {
		return wrap(osError(err), "Failed to move existing marketplace out of the way: %s", jsonc.Quote(paths.Native(c.path)))
	}
	if err := os.Rename(clone, c.path); err != nil {
		restore := os.Rename(backup, c.path)
		c.remove("clone", clone)
		if restore != nil {
			return wrap(osError(err), "Failed to replace marketplace snapshot, and restore also failed: %s", osError(restore))
		}
		return wrap(osError(err), "Failed to replace marketplace snapshot")
	}
	c.remove("backup", backup)
	return nil
}

func (c *MarketplaceRegistry) marketplaceCommit() (string, error) {
	out, err := gitOutput(c.git, c.path, "Failed to get marketplace commit", "rev-parse", "HEAD")
	if err != nil || !out.OK {
		return "", err
	}
	return strings.TrimSpace(out.Stdout), nil
}

func (c *MarketplaceRegistry) pathCommit(path string) (string, error) {
	out, err := gitOutput(c.git, c.path, "Failed to get path-specific commit",
		"log", "-1", "--format=%H", "--", stripDotSlash(path))
	if err != nil {
		return "", err
	}
	if commit := strings.TrimSpace(out.Stdout); out.OK && commit != "" {
		return commit, nil
	}
	return c.marketplaceCommit()
}
