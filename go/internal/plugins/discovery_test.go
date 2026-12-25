package plugins

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
)

func TestDisplayAuthorAndURL(t *testing.T) {
	plugin := func(source CatalogSource) *PluginInfo {
		return &PluginInfo{ID: "plugin@claude-plugins-official", Name: "plugin", Source: source, Marketplace: "claude-plugins-official"}
	}
	p := plugin(CatalogSource{Kind: "github", Location: "obra/superpowers"})
	p.Author = &CatalogAuthor{Name: "Anthropic"}
	if got := p.DisplayAuthor(testGit); got != "Anthropic" {
		t.Errorf("manifest author: %q", got)
	}
	p = plugin(CatalogSource{Kind: "git", Location: "https://github.com/obra/superpowers.git"})
	if got := p.DisplayAuthor(testGit); got != "obra" {
		t.Errorf("github owner: %q", got)
	}
	p = plugin(CatalogSource{Kind: "git-subdir", Location: "UI5/plugins-claude", Subdir: "plugins/ui5"})
	if p.DisplayAuthor(testGit) != "UI5" || p.GitHubURL(testGit) != "https://github.com/UI5/plugins-claude" {
		t.Errorf("shorthand: %q %q", p.DisplayAuthor(testGit), p.GitHubURL(testGit))
	}
	p = plugin(CatalogSource{Kind: "local", Location: "./external_plugins/autofix-bot"})
	homepage := "https://github.com/anthropics/claude-plugins-public/tree/main/external_plugins/autofix-bot"
	p.Homepage = &homepage
	if p.DisplayAuthor(testGit) != "anthropics" || p.GitHubURL(testGit) != homepage {
		t.Errorf("homepage: %q %q", p.DisplayAuthor(testGit), p.GitHubURL(testGit))
	}
	p.Homepage = nil
	if got := p.GitHubURL(testGit); got != "https://github.com/anthropics/claude-plugins-official/tree/main/external_plugins/autofix-bot" {
		t.Errorf("official: %q", got)
	}
}

const uiManifest = `{"name":"ui-test-market","owner":{"name":"UI"},
	"plugins":[{"name":"ui-fixture","source":"./plugins/ui-fixture"}]}`

// registryJSON goes through json.Marshal: a Windows path pasted into a string
// literal would make "\U" an invalid escape.
func registryJSON(t *testing.T, location string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"ui-test-market": map[string]any{
		"source": map[string]string{"source": "directory", "path": location}, "installLocation": location,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRegistryFixtureSurvivesAWindowsPath(t *testing.T) {
	const win = `C:\Users\a\Temp\market`
	pluginsDir := t.TempDir()
	writeFile(t, filepath.Join(pluginsDir, "known_marketplaces.json"), registryJSON(t, win))
	if known := knownMarketplaces(pluginsDir, output.Log{}); known["ui-test-market"] != win {
		t.Errorf("%v", known)
	}
}

func scan(t *testing.T, pluginsDir string) *Registry {
	t.Helper()
	r := newRegistry(DiscoveryConfig{pluginsDir, "marketplaces"}, output.Log{})
	if err := r.scanMarketplaces(); err != nil {
		t.Fatal(err)
	}
	return r
}

// A "directory" marketplace is only known through known_marketplaces.json.
func TestExternalMarketplaceIsDiscovered(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, ".claude/plugins")
	external := filepath.Join(tmp, "elsewhere", "plugin-market")
	writeFile(t, filepath.Join(external, ".claude-plugin/marketplace.json"), uiManifest)
	writeFile(t, filepath.Join(external, "plugins/ui-fixture/.keep"), "")
	writeFile(t, filepath.Join(pluginsDir, "known_marketplaces.json"), registryJSON(t, external))

	if known := knownMarketplaces(pluginsDir, output.Log{}); known["ui-test-market"] != external {
		t.Fatalf("known roots: %v", known)
	}
	if c := loadMarketplace(external, output.Log{}); c == nil || c.Name != "ui-test-market" {
		t.Fatalf("load: %+v", c)
	}
	p := scan(t, pluginsDir).Get("ui-fixture@ui-test-market")
	if p == nil || p.LocalPath == nil || filepath.Clean(*p.LocalPath) != filepath.Join(external, "plugins/ui-fixture") {
		t.Errorf("%+v", p)
	}
}

func TestRegistryOutranksAStaleCopy(t *testing.T) {
	tmp := t.TempDir()
	pluginsDir := filepath.Join(tmp, ".claude/plugins")
	external := filepath.Join(tmp, "elsewhere", "market")
	writeFile(t, filepath.Join(pluginsDir, "marketplaces/ui-test-market/.claude-plugin/marketplace.json"),
		`{"name":"ui-test-market","owner":{"name":"UI"},"plugins":[{"name":"stale-only","source":"./plugins/stale-only"}]}`)
	writeFile(t, filepath.Join(external, ".claude-plugin/marketplace.json"), uiManifest)
	writeFile(t, filepath.Join(pluginsDir, "known_marketplaces.json"), registryJSON(t, external))
	r := scan(t, pluginsDir)
	if r.Get("ui-fixture@ui-test-market") == nil || r.Get("stale-only@ui-test-market") != nil {
		t.Errorf("%+v", r.All())
	}
}

func TestScannedDirAndOverlap(t *testing.T) {
	pluginsDir := filepath.Join(t.TempDir(), ".claude/plugins")
	inside := filepath.Join(pluginsDir, "marketplaces", "ui-test-market")
	writeFile(t, filepath.Join(inside, ".claude-plugin/marketplace.json"), uiManifest)
	if got := scan(t, pluginsDir).All(); len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	writeFile(t, filepath.Join(pluginsDir, "known_marketplaces.json"), registryJSON(t, inside))
	if got := scan(t, pluginsDir).All(); len(got) != 1 {
		t.Errorf("read twice: %+v", got)
	}
}

func TestBrokenRegistryYieldsNoRoots(t *testing.T) {
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	path := filepath.Join(pluginsDir, "known_marketplaces.json")
	for _, content := range []string{"", "{ not json", `{"m":{"source":{"source":"github","repo":"o/r"}}}`} {
		if content != "" {
			writeFile(t, path, content)
		}
		if got := knownMarketplaces(pluginsDir, output.Log{}); len(got) != 0 {
			t.Errorf("%q: %v", content, got)
		}
	}
	root := t.TempDir()
	if loadMarketplace(root, output.Log{}) != nil {
		t.Error("no manifest")
	}
	writeFile(t, filepath.Join(root, ".claude-plugin/marketplace.json"), "{")
	if loadMarketplace(root, output.Log{}) != nil {
		t.Error("broken manifest")
	}
}

func TestMarketplaceParsing(t *testing.T) {
	c, err := parseMarketplace([]byte(`{"name":"m","owner":{"name":"o"},"plugins":[
		{"name":"ok","source":"./plugins/ok"},
		{"name":"future","source":{"source":"some-new-kind"}},
		{"name":"string-author","author":"Someone","source":"./x"}]}`), output.Log{})
	if err != nil || len(c.Plugins) != 1 || c.Plugins[0].Name != "ok" {
		t.Errorf("one unreadable plugin: %+v %v", c, err)
	}
	c, err = parseMarketplace([]byte(`{"$schema":"https://anthropic.com/claude-code/marketplace.schema.json",
		"name":"test-marketplace","description":"Test marketplace","owner":{"name":"Test"},"plugins":[
		{"name":"local-plugin","description":"A local plugin","source":"./plugins/local-plugin"},
		{"name":"github-plugin","description":"A GitHub plugin","source":{"source":"github","repo":"owner/repo"}},
		{"name":"url-plugin","description":"A URL plugin","source":{"source":"url","url":"https://example.com/repo.git"}}]}`), output.Log{})
	if err != nil || c.Name != "test-marketplace" || len(c.Plugins) != 3 {
		t.Fatalf("%+v %v", c, err)
	}
	var names []string
	for _, p := range c.Plugins {
		names = append(names, p.Source.listed().DisplayName())
	}
	want := []string{"local:./plugins/local-plugin", "github:owner/repo", "git:https://example.com/repo.git"}
	if !slices.Equal(names, want) {
		t.Errorf("%q", names)
	}
	c, err = parseMarketplace([]byte(`{"name":"m","owner":{"name":"o"},"plugins":[
		{"name":"pinned","source":{"source":"github","repo":"owner/repo","ref":"v1"}}]}`), output.Log{})
	if err != nil || len(c.Plugins) != 1 || *c.Plugins[0].Source.Ref != "v1" || c.Plugins[0].Source.listed().Ref != nil {
		t.Errorf("the catalog must not show the ref: %+v %v", c, err)
	}
}

func TestEnrichFromManifest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "superpowers")
	writeFile(t, filepath.Join(dir, ".claude-plugin/plugin.json"), `{"name":"superpowers","version":"5.0.7",
		"description":"test plugin","author":{"name":"Anthropic","email":"team@example.com"},
		"homepage":"https://example.com","repository":"https://github.com/example/superpowers",
		"keywords":["testing","debugging"],"skills":"skills","mcpServers":{"docs":{"command":"node"}}}`)
	p := &PluginInfo{ID: "superpowers@test", Name: "superpowers", Marketplace: "test",
		Source: CatalogSource{Kind: "local", Location: "./superpowers"}}
	enrichFromManifest(dir, p, output.Log{})
	if *p.Version != "5.0.7" || p.Author.Name != "Anthropic" || *p.Homepage != "https://example.com" ||
		*p.Repository != "https://github.com/example/superpowers" ||
		!slices.Equal(p.Keywords, []string{"testing", "debugging"}) || !p.HasSkills || !p.HasMCP || p.HasHooks {
		t.Errorf("%+v", p)
	}
}

func TestNewRegistry(t *testing.T) {
	home := setHome(t)
	pluginsDir := filepath.Join(home, ".claude/plugins")
	writeFile(t, filepath.Join(pluginsDir, "marketplaces/ui-test-market/.claude-plugin/marketplace.json"), uiManifest)
	writeFile(t, filepath.Join(pluginsDir, "plugin-catalog-cache.json"),
		`{"catalog":{"plugins":{"ui-fixture@ui-test-market":{"unique_installs":7}}}}`)
	writeFile(t, filepath.Join(pluginsDir, "install-counts-cache.json"),
		`{"counts":[{"plugin":"ui-fixture@ui-test-market","unique_installs":1},{"plugin":"only@local","unique_installs":3}]}`)
	testhome.InstallClaude(t, `[{"id":"ui-fixture@ui-test-market","version":"2","scope":"user","enabled":true,"installPath":"/x"},
		{"id":"only@local","version":"","scope":"user","enabled":false,"installPath":"/y"}]`)
	r, err := NewRegistry(DefaultDiscoveryConfig(), output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	listed, only := r.Get("ui-fixture@ui-test-market"), r.Get("only@local")
	if !listed.Installed || !*listed.Enabled || *listed.InstallCount != 7 || listed.DisplayVersion() != "2" {
		t.Errorf("%+v", listed)
	}
	if !only.Installed || *only.Enabled || *only.InstallCount != 3 || only.DisplayVersion() != "latest" {
		t.Errorf("%+v", only)
	}
}
