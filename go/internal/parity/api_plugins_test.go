package parity

// The plugin routes against the Rust server, both driving the scripted fake
// claude of the plugin command tests. Its log of calls is part of the compared
// files.

import (
	"path/filepath"
	"runtime"
	"testing"
)

// pluginHome is one installed plugin with everything a plugin can ship, its
// marketplace, and a claude that answers script on top of the listings.
func pluginHome(script map[string][]reply) func(*sandbox) {
	return func(s *sandbox) {
		installFakeClaude(s, nil)
		delete(s.Vars, fakeClaudeEnv)
		dir := filepath.Join(s.Root, "claude")
		s.Vars[writerClaudeEnv] = dir

		// Forward slashes: both builds print the paths claude gave them.
		root := filepath.ToSlash(s.Home)
		install := root + "/.claude/plugins/cache/mk/kit/1.2.3"
		market := root + "/.claude/plugins/marketplaces/mk"
		at := func(path string) string { return filepath.Join(s.Home, filepath.FromSlash(path)) }
		cached := ".claude/plugins/cache/mk/kit/1.2.3/"
		s.write(at(cached+".claude-plugin/plugin.json"), `{"name":"kit","version":"1.2.3","description":"A <kit> & more",`+
			`"author":{"name":"Ann","email":"ann@example.com"},"homepage":"https://example.com","repository":"https://github.com/o/kit.git",`+
			`"license":"MIT","keywords":[],"skills":["./extra"],"agents":"./agents","userConfig":{"z":{"type":"string"},"a":1.50}}`)
		s.write(at(cached+"hooks/hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"x","timeout":5}]},{"hooks":[]}]}}`)
		s.write(at(cached+".mcp.json"), `{"mcpServers":{"srv":{"command":"run","args":["-a"],"env":{"K":"v"},"headers":{},"note":"n"}}}`)
		s.write(at(cached+"skills/beta/SKILL.md"), "---\nname: beta\ndescription: B\n---\nbody\n")
		s.write(at(cached+"skills/nothing/readme"), "no skill here")
		s.write(at(cached+"extra/alpha/SKILL.md"), "---\nname: alpha\ndescription: A\n---\nbody\n")
		s.write(at(cached+"extra/beta/SKILL.md"), "---\nname: beta\ndescription: second\n---\nbody\n")
		s.write(at(".claude/plugins/marketplaces/mk/.claude-plugin/marketplace.json"), `{"name":"mk","owner":{"name":"Own"},`+
			`"plugins":[{"name":"kit","source":"./plugins/kit","description":"catalog kit","category":"dev"}]}`)
		s.write(at(".claude/plugins/marketplaces/mk/.git/config"), "[remote \"origin\"]\n\turl = git@github.com:o/mk.git\n")
		s.write(at(".claude/plugins/install-counts-cache.json"), `{"counts":[{"plugin":"kit@mk","unique_installs":42}]}`)
		s.write(at(".claude/settings.json"), `{"theme":"dark", "pluginConfig":{"kit@mk":{"z":"1","a":[1E3,null]}},"enabledPlugins":{}}`+"\n")

		list := []obj{installed("kit@mk", "user", true, install), installed("kit@mk", "project", false, install)}
		answers := map[string][]reply{
			"plugin list --json": {{Out: encode(list)}},
			"plugin marketplace list --json": {{Out: encode([]obj{
				{"name": "mk", "source": "github", "repo": "o/mk", "installLocation": market},
				{"name": "g", "source": "git", "url": "https://example.com/g.git", "installLocation": "/l/g"},
				{"name": "u", "source": "url", "url": "https://example.com/m.json", "installLocation": "/l/u"},
				{"name": "d", "source": "directory", "path": "/srv/d", "installLocation": "/srv/d"},
			})}},
			"--version": {{Out: "2.0.1 (Claude Code)\n"}},
		}
		for call, replies := range script {
			answers[call] = replies
		}
		s.write(filepath.Join(dir, "script.json"), encode(answers))
	}
}

func pluginCases() []apiCase {
	const id = "?plugin_id=kit%40mk"
	fails := reply{Err: "✘ Failed to do it: boom\n", Fail: true}
	body := func(extra string) string { return `{"plugin_id":"kit@mk"` + extra + `}` }
	lifecycle := []apiCall{
		send("POST /plugins/enable"+id, ""), send("POST /plugins/enable"+id+"&scope=project", ""),
		send("POST /plugins/disable"+id+"&scope=user", ""), send("POST /plugins/disable"+id, ""),
		send("POST /plugins/install", body("")), send("POST /plugins/install", body(`,"scope":"project"`)),
		send("POST /plugins/update", body(`,"scope":"user"`)),
		send("POST /plugins/uninstall", body("")),
		send("POST /plugins/uninstall", body(`,"scope":"project","keep_data":true,"prune":true`)),
		send("POST /plugins/prune", "{}"), send("POST /plugins/prune", `{"scope":"local","dry_run":true}`),
		send("POST /plugins/validate", `{"path":"/nowhere/at all"}`),
		send("POST /plugins/marketplaces", `{"source":"o/x"}`),
		send("POST /plugins/marketplaces", `{"source":"o/x","scope":"project","sparse":["a","b"]}`),
		send("DELETE /plugins/marketplaces/mk", ""),
		send("POST /plugins/marketplaces/mk/update", ""), send("POST /plugins/marketplaces/nope/update", ""),
		send("POST /plugins/marketplaces/x/update", ""),
		send("POST /plugins-market/update", ""),
	}
	failing := map[string][]reply{}
	for _, call := range []string{
		"plugin enable kit@mk", "plugin enable kit@mk --scope project", "plugin disable kit@mk --scope user", "plugin disable kit@mk",
		"plugin install kit@mk --scope user", "plugin install kit@mk --scope project", "plugin update kit@mk --scope user",
		"plugin uninstall kit@mk --scope user -y", "plugin prune --scope user -y", "plugin prune --scope local -y --dry-run",
		"plugin validate /nowhere/at all", "plugin marketplace add o/x --scope user",
		"plugin marketplace remove mk", "plugin marketplace update",
	} {
		failing[call] = []reply{fails}
	}
	added := map[string][]reply{"plugin marketplace list --json": {
		{Out: "[]"}, {Out: `[{"name":"x","source":"github","repo":"o/x","installLocation":"/l/x"}]`},
		{Out: "[]"}, {Out: `[{"name":"x","source":"github","repo":"o/x","installLocation":"/l/x"}]`},
	}, "plugin prune --scope user -y": {{Out: "  Removed 2\n\n"}}}
	return []apiCase{
		{name: "plugin reads", seed: pluginHome(nil), calls: []apiCall{
			get("/plugins"), get("/plugins/detail" + id), get("/plugins/config" + id), get("/plugins-market"),
			get("/plugins/cli/status"), get("/plugins/marketplaces"),
		}},
		{name: "plugin refusals", seed: pluginHome(nil), calls: []apiCall{
			get("/plugins/detail"), get("/plugins/detail?plugin_id=nope"), get("/plugins/detail?plugin_id=%40mk"),
			get("/plugins/detail?plugin_id=other%40mk"), get("/plugins/config?plugin_id=other%40mk"),
			send("POST /plugins/enable", ""), send("POST /plugins/enable"+id+"&scope=all", ""),
			send("POST /plugins/install", body(`,"scope":"all"`)), send("POST /plugins/install", body(`,"scope":null`)),
			send("POST /plugins/install", `{"plugin_id":"nope"}`), send("POST /plugins/install", "{}"),
			send("POST /plugins/uninstall", body(`,"prune":null`)), send("POST /plugins/uninstall", body(`,"prune":1`)),
			send("POST /plugins/prune", `{"scope":"x"}`), send("POST /plugins/validate", "{}"),
			send("POST /plugins/config", body("")), send("POST /plugins/config", body(`,"config":"{"`)),
			send("POST /plugins/config", body(`,"config":"[1]"`)),
			send("POST /plugins/config", `{"plugin_id":"other@mk","config":"{}"}`),
			send("POST /plugins/open-folder", ""), send("POST /plugins/open-folder?plugin_id=other%40mk", ""),
			send("POST /plugins/open-folder"+id+"&scope=local", ""), send("POST /plugins/open-folder"+id+"&scope=x", ""),
			send("POST /plugins/open-skill-in-editor", body(`,"skill_name":"nope","editor":"vs_code"`)),
			send("POST /plugins/open-skill-in-editor", body(`,"skill_name":"beta","editor":"vim"`)),
			send("POST /plugins/open-skill-in-editor", body(`,"skill_name":"beta","editor":"zed","scope":"local"`)),
		}},
		{name: "plugin config", seed: pluginHome(nil), calls: []apiCall{
			send("POST /plugins/config", body(`,"config":"{\"z\":2.50,\"a\":{\"k\":\"<v>\"}}"`)),
			get("/plugins/config" + id),
			send("DELETE /plugins/config"+id, ""),
			get("/plugins/config" + id),
		}},
		{name: "plugin changes", seed: pluginHome(added), calls: lifecycle},
		{name: "plugin changes claude refuses", seed: pluginHome(failing), calls: lifecycle},
		// The Go build looks at why claude failed when the source is on GitHub.
		{name: "plugin changes claude refuses for a GitHub marketplace", seed: func(s *sandbox) {
			pluginHome(failing)(s)
			s.write(filepath.Join(s.Home, ".claude", "plugins", "known_marketplaces.json"),
				`{"mk":{"source":{"source":"github","repo":"o/mk"},"installLocation":"`+
					filepath.ToSlash(s.Home)+`/.claude/plugins/marketplaces/mk"}}`)
		}, calls: []apiCall{
			send("POST /plugins/install", body("")), send("POST /plugins/update", body(`,"scope":"user"`)),
			send("POST /plugins/marketplaces/mk/update", ""), send("POST /plugins-market/update", ""),
		}},
		{name: "plugin listings claude refuses", seed: pluginHome(map[string][]reply{
			"plugin list --json": {fails}, "plugin marketplace list --json": {fails}, "--version": {fails},
		}), calls: []apiCall{
			get("/plugins"), get("/plugins/detail" + id), get("/plugins-market"), get("/plugins/cli/status"),
			get("/plugins/marketplaces"), send("POST /plugins/marketplaces", `{"source":"o/x"}`),
			send("POST /plugins/marketplaces/mk/update", ""), send("POST /plugins-market/update", ""),
		}},
		{name: "a plugin skill opens in an editor", unixOnly: true, seed: func(s *sandbox) {
			pluginHome(nil)(s)
			fakeEditor("code")(s)
		}, calls: []apiCall{
			send("POST /plugins/open-skill-in-editor", body(`,"skill_name":"alpha","editor":"vs_code"`)),
		}},
	}
}

func TestAPIPlugins(t *testing.T) {
	for _, c := range pluginCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.unixOnly && runtime.GOOS == "windows" {
				t.Skip("unix only")
			}
			runAPICase(t, c)
		})
	}
}
