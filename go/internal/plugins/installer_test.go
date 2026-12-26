package plugins

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
)

func writeMarketplace(t *testing.T, root string, plugins string) {
	t.Helper()
	writeFile(t, filepath.Join(root, ".claude-plugin/marketplace.json"),
		`{"name":"claude-plugins-official","description":"test","owner":{"name":"A"},"plugins":[`+plugins+`]}`)
}

const phpLSP = `{"name":"php-lsp","description":"PHP language server","version":"1.0.0",
	"author":{"name":"Anthropic"},"source":"./plugins/php-lsp",
	"lspServers":{"intelephense":{"command":"intelephense","args":["--stdio"]}}}`

func TestCatalogLocalPluginWithoutManifest(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "plugins/php-lsp/README.md"), "placeholder")
	writeMarketplace(t, root, phpLSP)
	catalog := NewMarketplaceRegistry(root, []string{"plugins/"}, "", testGit, output.Log{})

	m, err := catalog.Manifest("php-lsp")
	if err != nil || m.Name != "php-lsp" || *m.Version != "1.0.0" || m.Author.Name != "Anthropic" {
		t.Fatalf("%+v %v", m, err)
	}
	t.Setenv("PATH", filepath.Dir(gitBin))
	target := filepath.Join(root, "installed/php-lsp")
	if _, err := catalog.Install("php-lsp", target); err != nil {
		t.Fatal(err)
	}
	var written struct {
		Name       string
		LSPServers map[string]any `json:"lspServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(target, ".claude-plugin/plugin.json"))), &written); err != nil {
		t.Fatal(err)
	}
	if written.Name != "php-lsp" || written.LSPServers["intelephense"] == nil {
		t.Errorf("%+v", written)
	}
	if _, err := catalog.Install("absent", target); err == nil || err.Error() != "Plugin not found in marketplace: absent" {
		t.Error(err)
	}
}

func TestCatalogUpdateReplacesASnapshot(t *testing.T) {
	if gitBin == "" {
		t.Skip("git is not installed")
	}
	t.Setenv("PATH", filepath.Dir(gitBin))
	source := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "plugins/demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMarketplace(t, source, "")
	writeFile(t, filepath.Join(source, "README.md"), "fresh")
	for _, args := range [][]string{{"init"}, {"add", "."},
		{"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "init"}} {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = source
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot")
	writeMarketplace(t, snapshot, "")
	writeFile(t, filepath.Join(snapshot, "README.md"), "stale")

	catalog := NewMarketplaceRegistry(snapshot, []string{"plugins/"}, source, testGit, output.Log{})
	t.Setenv("GIT_DIR", filepath.Join(source, "elsewhere")) // as in a git hook
	for range 2 {                                           // replace the copy, then pull the clone
		if err := catalog.Update(); err != nil {
			t.Fatal(err)
		}
		if !isGitRepository(snapshot) || readFile(t, filepath.Join(snapshot, "README.md")) != "fresh" {
			t.Fatal("not refreshed")
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(snapshot)); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	if commit, err := catalog.pathCommit("./README.md"); err != nil || len(commit) != 40 {
		t.Errorf("%q %v", commit, err)
	}
}

func TestRepositoryURLs(t *testing.T) {
	home := setHome(t)
	market := filepath.Join(home, ".claude/plugins/marketplaces/glincker-marketplace")
	writeMarketplace(t, market, `{"name":"workflow-composer","description":"desc","source":"./skills/automation/workflow-composer"}`)
	writeFile(t, filepath.Join(market, ".git/config"),
		"[remote \"origin\"]\n\turl = https://github.com/GLINCKER/claude-code-marketplace.git\n")
	in, err := NewInstaller(testGit, output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	id := ID{"workflow-composer", "glincker-marketplace"}
	want := "https://github.com/GLINCKER/claude-code-marketplace/tree/HEAD/skills/automation/workflow-composer"
	for range 2 { // the second answer is cached
		if got := in.RepositoryURL(id); got != want {
			t.Errorf("%q", got)
		}
	}
	if !in.CanReinstall(id) || in.CanReinstall(ID{"x", "nowhere"}) || in.RepositoryURL(ID{"x", "nowhere"}) != "" {
		t.Error("reinstall")
	}
}

func TestMarketplacePath(t *testing.T) {
	const manifest = `{"name":"m","owner":{"name":"o"},"plugins":[]}`
	setup := func(t *testing.T) (in *Installer, home, marketplaces string) {
		home = setHome(t)
		in, err := NewInstaller(testGit, output.Log{})
		if err != nil {
			t.Fatal(err)
		}
		return in, home, filepath.Join(home, ".claude/plugins/marketplaces")
	}
	register := func(t *testing.T, home string) string {
		external := filepath.Join(home, "elsewhere", "market")
		writeFile(t, filepath.Join(external, ".claude-plugin/marketplace.json"), manifest)
		writeFile(t, filepath.Join(home, ".claude/plugins/known_marketplaces.json"), registryJSON(t, external))
		return external
	}
	t.Run("external marketplace found through the registry", func(t *testing.T) {
		in, home, marketplaces := setup(t)
		external := register(t, home)
		if err := os.MkdirAll(filepath.Join(marketplaces, "claude-plugins-official"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := in.marketplacePath("ui-test-market"); got != external || !in.isMarketplace("ui-test-market") {
			t.Error(got)
		}
	})
	t.Run("registry outranks a stale conventional copy", func(t *testing.T) {
		in, home, marketplaces := setup(t)
		writeFile(t, filepath.Join(marketplaces, "ui-test-market/.claude-plugin/marketplace.json"), manifest)
		external := register(t, home)
		if got := in.marketplacePath("ui-test-market"); got != external {
			t.Error(got)
		}
	})
	t.Run("conventional layout still wins", func(t *testing.T) {
		in, _, marketplaces := setup(t)
		sibling := filepath.Join(marketplaces, "in-place")
		writeFile(t, filepath.Join(sibling, ".claude-plugin/marketplace.json"), manifest)
		if got := in.marketplacePath("in-place"); filepath.Clean(got) != sibling {
			t.Error(got)
		}
		if got := in.marketplacePath("nowhere"); filepath.Clean(got) != filepath.Join(marketplaces, "nowhere") || in.isMarketplace("nowhere") {
			t.Error(got)
		}
	})
}

func TestLifecycle(t *testing.T) {
	setHome(t)
	testhome.InstallClaude(t, `[{"id":"a@m","version":"3","scope":"user","enabled":true,"installPath":"/x"}]`)
	in, err := NewInstaller(testGit, output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	id := ID{"a", "m"}
	// The fake answers every call with the same list.
	if info, err := in.Install(id, ScopeGlobal); err != nil || info.Version != "3" || info.Scope != "global" {
		t.Errorf("%+v %v", info, err)
	}
	if _, err := in.Update(id, ScopeProject); err == nil || err.Error() != "plugin a@m not found in CLI list after operation" {
		t.Error(err)
	}
	if ok, err := in.IsInstalled(id, ScopeGlobal); err != nil || !ok {
		t.Error(ok, err)
	}
	if err := in.Uninstall(id, ScopeGlobal, true, true); err != nil {
		t.Error(err)
	}
}

func TestGitHubOwnerRepo(t *testing.T) {
	for _, url := range []string{"https://github.com/trusted/plugin/tree/main/example", "git@github.com:trusted/plugin.git"} {
		if owner, repo, ok := githubOwnerRepo(testGit, url); !ok || owner != "trusted" || repo != "plugin" {
			t.Errorf("%s: %s %s %v", url, owner, repo, ok)
		}
	}
	for _, url := range []string{"https://evil.example/trusted/plugin", "https://gitlab.com/trusted/plugin"} {
		if _, _, ok := githubOwnerRepo(testGit, url); ok {
			t.Errorf("%s accepted", url)
		}
	}
	if got := normalizeRepositoryURL(testGit, "railwayapp/railway-skills"); got != "https://github.com/railwayapp/railway-skills" {
		t.Error(got)
	}
	c := &MarketplaceRegistry{git: testGit}
	if got := c.archiveURLs("o/r.git", ""); strings.Join(got, " ") !=
		"https://github.com/o/r/tarball/refs/heads/main https://github.com/o/r/tarball/refs/heads/master" {
		t.Error(got)
	}
	if got := c.archiveURLs("o/r", "abc"); len(got) != 1 || got[0] != "https://github.com/o/r/tarball/abc" {
		t.Error(got)
	}
}

func TestResolvePluginDir(t *testing.T) {
	for _, c := range []struct {
		manifestDir string
		candidates  []string
		wrapped     bool
	}{
		{"", []string{"demo-plugin", ""}, false},
		{"demo-plugin", []string{"demo-plugin", ""}, false},
		{"repo-wrapper/plugins/demo-plugin", []string{"plugins/demo-plugin"}, true},
	} {
		tmp := t.TempDir()
		dir := filepath.Join(tmp, c.manifestDir)
		writeFile(t, filepath.Join(dir, ".claude-plugin/plugin.json"), `{"name":"demo-plugin","description":"test","author":{"name":"A"}}`)
		resolve := resolvePluginDir
		if c.wrapped {
			resolve = resolveWrapped
		}
		if got := resolve(tmp, c.candidates); filepath.Clean(got) != dir {
			t.Errorf("%q: %q", c.manifestDir, got)
		}
	}
}
