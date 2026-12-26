package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
)

func TestCLIError(t *testing.T) {
	stderr := "✘ Failed to install plugin \"x@y\": Plugin \"x\" not found in marketplace \"y\"\n"
	if got := cliError(stderr); got != `Failed to install plugin "x@y": Plugin "x" not found in marketplace "y"` {
		t.Errorf("message after the glyph: %q", got)
	}
	for _, none := range []string{"just some random text", "", "✘   "} {
		if got := cliError(none); got != "" {
			t.Errorf("%q: %q", none, got)
		}
	}
}

// One entry with an unknown future source tag must not blank the whole list.
func TestLenientSkipsBadEntries(t *testing.T) {
	list := value(t, `[{"name":"ok","source":"github","repo":"o/r","installLocation":"/x"},
		{"name":"future","source":"some-new-kind","blob":1,"installLocation":"/y"}]`).([]any)
	kept := lenient(list, "marketplace", output.Log{}, decodeMarketplace)
	if len(kept) != 1 || kept[0].Name != "ok" {
		t.Errorf("%+v", kept)
	}
}

func TestPluginListSkipsBadEntry(t *testing.T) {
	bin := testhome.InstallClaude(t, `[
 {"id":"good@m","version":"1","scope":"user","enabled":true,"installPath":"/x","installedAt":"t","lastUpdated":"t"},
 {"id":"broken@m","scope":"user"}
]`)
	cli, err := NewCLI(output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	if cli.Binary != bin {
		t.Fatalf("not the fake claude: %s", cli.Binary)
	}
	got, err := cli.PluginList()
	if err != nil || len(got) != 1 || got[0].ID != "good@m" {
		t.Errorf("%+v %v", got, err)
	}
}

// Whether a claude is installed outside PATH depends on the machine; an error
// must say how to get one.
func TestNewCLIFindsBinaryOrReturnsInstallHint(t *testing.T) {
	if _, err := NewCLI(output.Log{}); err != nil && !strings.Contains(err.Error(), "claude CLI not found") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestInstallScope(t *testing.T) {
	for scope, want := range map[InstallScope]string{ScopeGlobal: "user", ScopeProject: "project", ScopeLocal: "local"} {
		if got := scope.cli(); got != want {
			t.Errorf("%s: %s", scope, got)
		}
	}
	var log strings.Builder
	if ParseInstallScope("user", output.Log{}) != ScopeGlobal || ParseInstallScope("odd", output.Log{W: &log}) != ScopeGlobal {
		t.Error("parse")
	}
	if log.String() != "warning: Unknown install scope 'odd', defaulting to global\n" {
		t.Errorf("%q", &log)
	}
}

func TestFallbackCandidates(t *testing.T) {
	got := claudeCandidates()
	for _, want := range []string{"/opt/homebrew/bin/claude", "/home/linuxbrew/.linuxbrew/bin/claude"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if isExecutableFile(filepath.Join(dir, "missing-claude")) || !isExecutableFile(exe) || isExecutableFile(dir) {
		t.Error("executable test")
	}
}

func TestDecodeInstalledPlugin(t *testing.T) {
	p, err := decodeInstalled(value(t, `{
		"id": "commit-commands@claude-plugins-official",
		"version": "76b35e91d1c9",
		"scope": "user",
		"enabled": true,
		"installPath": "/Users/mac/.claude/plugins/cache/claude-plugins-official/commit-commands/76b35e91d1c9",
		"installedAt": "2026-05-12T04:53:07.169Z",
		"lastUpdated": "2026-05-12T04:53:07.169Z"
	}`))
	if want := (InstalledPlugin{
		ID: "commit-commands@claude-plugins-official", Version: "76b35e91d1c9", Scope: "user", Enabled: true,
		InstallPath: "/Users/mac/.claude/plugins/cache/claude-plugins-official/commit-commands/76b35e91d1c9",
		InstalledAt: "2026-05-12T04:53:07.169Z", LastUpdated: "2026-05-12T04:53:07.169Z",
	}); err != nil || p != want {
		t.Errorf("%+v %v", p, err)
	}
	p, err = decodeInstalled(value(t, `{
		"id": "prompt-glance@skills-dir",
		"version": "0.1.0",
		"scope": "user",
		"enabled": true,
		"installPath": "/Users/audi/.claude/skills/prompt-glance",
		"hasUserConfig": true
	}`))
	if err != nil || p.ID != "prompt-glance@skills-dir" || p.InstalledAt != "" || p.LastUpdated != "" {
		t.Errorf("skills-dir plugin without timestamps: %+v %v", p, err)
	}
	p, err = decodeInstalled(value(t, `{
		"id": "x@y",
		"version": "1.0.0",
		"scope": "project",
		"enabled": false,
		"installPath": "/tmp/x",
		"installedAt": "2026-01-01T00:00:00.000Z",
		"lastUpdated": "2026-01-02T00:00:00.000Z"
	}`))
	if err != nil || p.Enabled || p.Scope != "project" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestDecodeMarketplace(t *testing.T) {
	for _, c := range []struct{ json, name, kind, value, location string }{
		{`{
			"name": "claude-plugins-official",
			"source": "github",
			"repo": "anthropics/claude-plugins-official",
			"installLocation": "/Users/mac/.claude/plugins/marketplaces/claude-plugins-official"
		}`, "claude-plugins-official", "github", "anthropics/claude-plugins-official",
			"/Users/mac/.claude/plugins/marketplaces/claude-plugins-official"},
		{`{
			"name": "claude-code-warp",
			"source": "git",
			"url": "https://github.com/warpdotdev/claude-code-warp.git",
			"installLocation": "/Users/mac/.claude/plugins/marketplaces/claude-code-warp"
		}`, "claude-code-warp", "git", "https://github.com/warpdotdev/claude-code-warp.git",
			"/Users/mac/.claude/plugins/marketplaces/claude-code-warp"},
		{`{
			"name": "x",
			"source": "url",
			"url": "https://example.com/marketplace.json",
			"installLocation": "/tmp/x"
		}`, "x", "url", "https://example.com/marketplace.json", "/tmp/x"},
		// What claude emits for a local directory.
		{`{
			"name": "audi-agent-tool",
			"source": "directory",
			"path": "/Users/audi/GoogleDrive/audi-agent-tool",
			"installLocation": "/Users/audi/GoogleDrive/audi-agent-tool"
		}`, "audi-agent-tool", "directory", "/Users/audi/GoogleDrive/audi-agent-tool",
			"/Users/audi/GoogleDrive/audi-agent-tool"},
		{`{
			"name": "x",
			"source": "local",
			"path": "/tmp/x",
			"installLocation": "/tmp/x"
		}`, "x", "directory", "/tmp/x", "/tmp/x"},
	} {
		m, err := decodeMarketplace(value(t, c.json))
		if err != nil || m != (Marketplace{c.name, MarketplaceRef{c.kind, c.value}, c.location}) {
			t.Errorf("%s: %+v %v", c.json, m, err)
		}
	}
}

// One directory entry used to break the whole list.
func TestMarketplaceListWithMixedSources(t *testing.T) {
	testhome.InstallClaude(t, `[
		{"name":"a","source":"github","repo":"o/r","installLocation":"/x/a"},
		{"name":"b","source":"directory","path":"/p/b","installLocation":"/p/b"}
	]`)
	cli, err := NewCLI(output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := cli.MarketplaceList()
	want := []Marketplace{{"a", MarketplaceRef{"github", "o/r"}, "/x/a"}, {"b", MarketplaceRef{"directory", "/p/b"}, "/p/b"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestDecodeAvailable(t *testing.T) {
	p, err := decodeAvailable(value(t, `{
		"pluginId": "session-report@anthropic-plugin-directory",
		"name": "session-report",
		"marketplaceName": "anthropic-plugin-directory",
		"source": {
			"source": "git-subdir",
			"url": "https://github.com/anthropics/claude-plugins-official",
			"path": "plugins/session-report",
			"sha": "a9fd21643fc10eb9c8c8b581902f6259937fa1a4"
		}
	}`))
	if err != nil || p.Name != "session-report" || p.Description != "" {
		t.Errorf("without description: %+v %v", p, err)
	}
	p, err = decodeAvailable(value(t, `{
		"pluginId": "commit-commands@claude-plugins-official",
		"name": "commit-commands",
		"description": "Commands for git commit workflows",
		"marketplaceName": "claude-plugins-official",
		"source": "./plugins/commit-commands",
		"installCount": 133619
	}`))
	if err != nil || p.InstallCount != 133619 || p.Source.Tag != "" || p.Source.Location != "./plugins/commit-commands" {
		t.Errorf("string source: %+v %v", p, err)
	}
	p, err = decodeAvailable(value(t, `{
		"pluginId": "42crunch-api-security-testing@claude-plugins-official",
		"name": "42crunch-api-security-testing",
		"description": "Automate API security",
		"marketplaceName": "claude-plugins-official",
		"source": {
			"source": "git-subdir",
			"url": "https://github.com/42Crunch-AI/claude-plugins.git",
			"path": "plugins/api-security-testing",
			"ref": "v1.0.1",
			"sha": "56273e0e20762d76640838300a7431c4260cad32"
		},
		"installCount": 305
	}`))
	if err != nil {
		t.Fatal(err)
	}
	s := p.Source
	if s.Tag != "git-subdir" || s.Location != "https://github.com/42Crunch-AI/claude-plugins.git" ||
		s.Subdir != "plugins/api-security-testing" || *s.Ref != "v1.0.1" || !strings.HasPrefix(*s.SHA, "56273e0e") ||
		p.Description != "Automate API security" || p.InstallCount != 305 {
		t.Errorf("git-subdir source: %+v", p)
	}
	p, err = decodeAvailable(value(t, `{
		"pluginId": "atlassian@claude-plugins-official",
		"name": "atlassian",
		"description": "Connect to Atlassian products",
		"marketplaceName": "claude-plugins-official",
		"source": {
			"source": "url",
			"url": "https://github.com/atlassian/atlassian-mcp-server.git",
			"sha": "9b52fb18e184edc307ce33f8bf4cdf148dedf1f2"
		},
		"installCount": 67244
	}`))
	if err != nil || p.Source.Tag != "url" || p.Source.SHA == nil || !strings.HasPrefix(p.Source.Location, "https://") ||
		p.Description != "Connect to Atlassian products" || p.InstallCount != 67244 {
		t.Errorf("url source: %+v %v", p, err)
	}
}

func TestFullCatalog(t *testing.T) {
	testhome.InstallClaude(t, `{
		"installed": [],
		"available": [
			{
				"pluginId": "x@m",
				"name": "x",
				"description": "d",
				"marketplaceName": "m",
				"source": "./plugins/x",
				"installCount": 1
			}
		]
	}`)
	cli, err := NewCLI(output.Log{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := cli.PluginListAvailable()
	if err != nil || len(c.Installed) != 0 || len(c.Available) != 1 || c.Available[0].Name != "x" {
		t.Errorf("%+v %v", c, err)
	}
}

func TestSourceColumns(t *testing.T) {
	sha, ref, main := "abcdef1234567890", "v1.0.0", "main"
	for _, c := range []struct{ got, want string }{
		{gitRef("https://github.com/a/b", &ref, &sha), "https://github.com/a/b@abcdef123456"},
		{gitRef("base", &main, nil), "base@main"},
		{gitRef("base", nil, nil), "base"},
		{MarketplaceRef{"github", "a/b"}.String(), "github:a/b"},
		{MarketplaceRef{"git", "https://x"}.String(), "git:https://x"},
		{MarketplaceRef{"url", "https://x"}.String(), "https://x"},
		{MarketplaceRef{"directory", "/tmp/x"}.String(), "local:/tmp/x"},
		{Truncate("hello", 10), "hello"},
		{Truncate("hello", 5), "hello"},
		{Truncate("hello world", 5), "hell…"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
