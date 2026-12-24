package parity

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// files writes fixtures: keys starting with "~/" go under HOME, the rest under
// the project, which becomes the cwd when inside.
func files(inside bool, content map[string]string) func(*sandbox) {
	return func(s *sandbox) {
		for path, text := range content {
			if rest, ok := strings.CutPrefix(path, "~/"); ok {
				s.write(filepath.Join(s.Home, rest), text)
			} else {
				s.write(filepath.Join(s.Project, path), text)
			}
		}
		if inside {
			s.Dir = s.Project
		}
	}
}

// Every env and header map has one key: the Rust build prints them in HashMap
// order. The same goes for the server order of OpenCode.
var resourceFiles = map[string]string{
	"~/.claude.json": `{"mcpServers":{
		"fs":{"command":"npx","args":["-y","server","/a b"],"env":{"K":"v<>&"},"timeout":30},
		"web":{"type":"http","url":"https://h/mcp","headers":{"A":"b c"}},
		"old":{"type":"sse","url":"https://h/sse","disabled":true},
		"a-very-long-name":{"command":"an-extremely-long-command-that-will-be-cut-off","args":["--with","many","arguments"]}}}`,
	".mcp.json": `{"mcpServers":{"fs":{"command":"proj"},"only-project":{"url":"https://p/mcp"}}}`,
	"~/.codex/config.toml": "[mcp_servers.c]\ncommand = \"c\"\nargs = [\"x\"]\nstartup_timeout_sec = 9\n\n" +
		"[mcp_servers.r]\nurl = \"https://r\"\nenabled = false\n",
	"~/.config/opencode/opencode.json": `{"mcp":{"o":{"type":"local","command":["bin","a"],"environment":{"K":"v"}}}}`,
	"~/.openclaw/openclaw.json":        `{"mcp":{"servers":{"w":{"command":"c"},"x":{"url":"https://x","transport":"sse"}}}}`,
	"~/.grok/config.toml":              "[mcp_servers.g]\ncommand = \"g\"\n",
	"~/.vibe/config.toml":              "[[mcp_servers]]\nname = \"m\"\ntransport = \"stdio\"\ncommand = \"m\"\ntool_timeout_sec = 30.0\n",
	"~/.hermes/config.yaml":            "mcp_servers:\n  h:\n    command: h\n    args: [1, true]\n",
	"~/.cursor/mcp.json":               `{"mcpServers":{"cu":{"command":"cu"}}}`,
	// One server per toggle spelling, on and off.
	"~/.kiro/settings/mcp.json": `{"mcpServers":{"off":{"command":"c","disabled":true},"on":{"command":"c","disabled":false}}}`,
	"~/.omp/agent/mcp.json":     `{"mcpServers":{"off":{"command":"c","enabled":false},"on":{"command":"c","enabled":true}}}`,
	"~/.zcode/cli/config.json":  `{"mcp":{"servers":{"off":{"command":"c","enable":false},"on":{"command":"c","enable":true}}}}`,
	"~/.gemini/settings.json":   `{"mcpServers":{"ge":{"httpUrl":"https://ge"}}}`,

	"~/.claude/agents/review.md": "---\nname: review\ndescription: Reviews code\nmodel: opus\n---\nLine one\nline \"two\"\n",
	"~/.claude/agents/bare.md":   "no frontmatter\n",
	"~/.claude/agents/renamed.md": "---\nname: other\ndescription: " + strings.Repeat("长 description ", 8) +
		"\n---\n",
	"~/.claude/agents/skip.txt": "x",
	// Same name twice: the directory's own order decides which comes first.
	"~/.claude/agents/a.md":                      "---\nname: twin\n---\nA",
	"~/.claude/agents/b.md":                      "---\nname: twin\n---\nB",
	".claude/agents/review.md":                   "---\nname: review\n---\nproject body",
	".claude/agents/local.md":                    "---\nname: local\ndescription: |\n  two\n  lines\n---\nb",
	"~/.codex/agents/cx.toml":                    "name = \"cx\"\ndescription = \"d\"\ndeveloper_instructions = \"do\"\n",
	"~/.codex/agents/bad.toml":                   "name = ",
	"~/.copilot/agents/co.agent.md":              "---\nname: ignored\n---\nco",
	"~/.gemini/config/agents/ag/agent.md":        "---\ndescription: nested\n---\nag",
	"~/.config/opencode/agents/oc.md":            "---\ndescription: oc\n---\noc",
	"~/.grok/agents/gr.md":                       "gr",
	"~/.claude/skills/one/SKILL.md":              "---\nname: one\ndescription: d\n---\n",
	"~/.claude/skills/group/two/skill.md":        "---\nname: two\ndescription: d\n---\n",
	"~/.claude/skills/dup/SKILL.md":              "---\nname: one\ndescription: d\n---\n",
	"~/.claude/skills/broken/SKILL.md":           "nothing",
	"~/.claude/skills/broken/inner/SKILL.md":     "---\nname: inner\ndescription: d\n---\n",
	"~/.claude/skills/nodescription/SKILL.md":    "---\nname: n\n---\n",
	"~/.agents/skills/shared/SKILL.md":           "---\nname: shared\ndescription: d\n---\n",
	".claude/skills/one/SKILL.md":                "---\nname: one\ndescription: d\n---\n",
	".claude/skills/project-only-skill/SKILL.md": "---\nname: p\ndescription: d\n---\n",
}

func TestResources(t *testing.T) {
	var cases []parityCase
	add := func(name, args string, fixture func(*sandbox)) {
		cases = append(cases, parityCase{name: name, args: line(args), fixture: fixture})
	}
	for _, args := range []string{
		"get mcps", "get mcps --json", "-v get mcps", "get mcp -g --json", "--all get mcps", "--all get mcps --json -v",
		"-p get mcps --json", "-p -v get mcps",
		"-a codex get mcps --json", "-a opencode get mcps --json", "-a openclaw get mcps --json",
		"-a grok get mcps --json", "-a mistral get mcps --json", "-a hermes get mcps --json",
		"-a gemini get mcps --json", "-a pi get mcps",
		"-a kiro get mcps --json", "-a omp get mcps --json", "-a zcode get mcps --json", "-a pi get mcps --json -v",
		"-a claude,codex get mcps", "-a codex,claude get mcps --json -v", "-a claude,claude get mcps",
		"-a all get mcps", "-a all get mcps --json", "-a all -v get mcps", "-a all --all -v get mcps --json",
		"-a all -p get mcps", "-a claude,codex --all get mcps",

		"get sub-agents", "get sub-agents --json", "-v get sub-agent", "--all get sub-agents --json -v",
		"-p get sub-agents", "-a codex get sub-agents --json", "-a copilot get sub-agents --json",
		"-a antigravity get sub-agents --json", "-a opencode get sub-agents", "-a grok get sub-agents",
		"-a cursor get sub-agents", "-a cursor get sub-agents --json -v", "-a cursor,claude get sub-agents",
		"-a all get sub-agents", "-a all get sub-agents --json", "-a all --all get sub-agents",

		"describe mcps fs", "describe mcps fs --json -v", "describe mcps web", "describe mcps old",
		"describe mcp nope", "describe mcp nope --json -v", "--all describe mcps fs",
		"--all describe mcps only-project --json", "-p describe mcps fs",
		"describe sub-agents review", "describe sub-agents review --json", "describe sub-agents bare -v",
		"-a codex describe sub-agents cx", "--all describe sub-agents review --json",
		"describe sub-agents nope --json", "-a cursor describe sub-agents x --json -v", "describe sub-agents twin",

		"-v coverage", "-v coverage --json", "-v agents list",
	} {
		add(args, args, files(true, resourceFiles))
	}
	for _, args := range []string{"get mcps", "get sub-agents --json", "-v coverage -g"} {
		add("empty "+args, args, nil)
	}

	// A config that exists and does not parse: fatal alone, a warning in a fan-out.
	broken := map[string]map[string]string{
		"syntax":      {"~/.claude.json": "{"},
		"not a map":   {"~/.claude.json": `{"mcpServers":{"a":5}}`},
		"wrong value": {"~/.claude.json": `{"mcpServers":{"a":{"command":5}}}`},
		"project":     {".mcp.json": "[", "~/.claude.json": "{}"},
		"not utf-8":   {"~/.claude.json": "\xff"},
	}
	for name, content := range broken {
		for _, args := range []string{
			"get mcps", "get mcps --json -v", "describe mcps a --json", "-a claude,codex get mcps",
			"-a all get mcps --json", "--all get mcps --json", "-a all --all -v get mcps",
		} {
			add(name+" "+args, args, files(true, content))
		}
	}

	// Parser errors and odd values are worded by the Rust crates.
	const codex, hermes, claude = "~/.codex/config.toml", "~/.hermes/config.yaml", "~/.claude/agents/f.md"
	tomlDocs := []string{
		"=", "a = 1\na = 2", "[t]\n[t]", "[t", "a = [1,", "a = {b=1 c=2}", "a = \"x", "a = x", "a = 01",
		"a = 1979-02-30", "a = 18446744073709551616", "a.b = 1\n[a]", "a = 1\r", "# \x01",
		"[mcp_servers]\nc = {\n command = \"x\",\n}",
	}
	for i, doc := range tomlDocs {
		for _, agent := range []struct{ id, path string }{
			{"codex", codex}, {"grok", "~/.grok/config.toml"}, {"mistral", "~/.vibe/config.toml"},
		} {
			add(fmt.Sprintf("toml %d %s", i, agent.id), "-a "+agent.id+" get mcps --json",
				files(true, map[string]string{agent.path: doc}))
		}
	}
	server := "mcp_servers:\n  a:\n    command: c\n"
	for i, doc := range []string{
		"mcp_servers:\n  a:\n    command: !x c\n    args: [!x a]\n    enabled: !x false\n",
		server + "    z: !!int abc\n", server + "    x: 99999999999999999999999\n",
		server + "  a: {command: d}\n", "\ta: 1\n", "x: &a [*a]\n",
		// libyaml's own reading of tabs, plain scalars, aliases, tags and documents.
		server + "\t# comment\n", server + "\t\n", server + "    \t\n", "k:\t\n\t\nmcp_servers: {}\n",
		"mcp_servers:\n\t\n  s: {command: c}\n", "mcp_servers:\n  s:\n    command: *x.\n",
		"{mcpServers:{a:{command:'c'}}}", "mcp_servers: }%null\n", "a\nb: 1\n", "a: 'x\n---\n'", "a: \"\\q\"\n",
		server + "...\n...\n", server + "---\n", "%YAML 1.3\n---\n" + server, "%TAG !e! t:\n---\na: !f!x\n",
		"a: &x [\n", "a: |\n\tb\n", "a: 1\na: 2\nb: ]\n", "a: ]\n\x01",
		"a: &x 1\nb: &x 2\nc: &y z\nmcp_servers: {s: {command: *x, args: [*y]}}\n",
		"mcp_servers: {s: {command: !<tag:yaml.org,2002:str> 5, args: [!!str 1, ! 2, !%41 x, \"\\u4e2d\\\n \\x41\"]}}\n",
		"mcp_servers:\n  s:\n    command: >-\n      a\n      b\n\n        c\n    args:\n    - |2+\n       d\n\n    - e\n      f\n",
	} {
		add(fmt.Sprintf("hermes yaml %d", i), "-a hermes get mcps --json", files(true, map[string]string{hermes: doc}))
	}
	for i, front := range []string{"z: !t v", "z: !!int abc", "x: 99999999999999999999999", "description: !t d",
		"name: a\n\t", "name: a\ndescription: d\n\t# c", ": x", ": x\nname: a", "---", "!!str #: }]%nametrue}é",
		"name: a\n? x\n: y", "name: a\n...", "description: !!null x", "name: &n b\ndescription: *n", "name: [a]", "~", "''",
	} {
		add(fmt.Sprintf("frontmatter %d", i), "get sub-agents --json",
			files(true, map[string]string{claude: "---\n" + front + "\n---\nb"}))
	}
	// OpenCode's document is typed while it is read, so the first problem in the
	// text wins, repeated fields and later syntax errors included.
	for i, doc := range []string{
		`{"mcp":{"a":{"command":["b"],"command":["c"]}}}`,
		`{"mcp":{"a":{"command":null,"command":["c"]}}}`,
		`{"mcp":{"a":{"command":["b"],"env":{},"environment":{}}}}`,
		`{"mcp":{"a":{"command":["b"]}},"mcp":{}}`,
		`{"$schema":"x","$schema":"y"}`,
		`{"mcp":{"a":{"command":["b"]},"a":{"command":["c"]}}}`,
		`{"mcp":{"a":{"command":5},"a":{"command":["c"]}}}`,
		`{"mcp":{"a":{"command":["b"],"z":1,"z":2,"env":{"K":"1","K":"2"}}},"x":1,"x":2}`,
		`{"mcp":{"a":{"command":["b"],"env":{"K":1,"K":"2"}}}}`,
		`{"mcp":{"a":{"type":"local","command":"first","command":["b"]}}}`,
		`{"mcp":{"a":{"type":"remote","url":1,"url":"https://x"}}}`,
		`{"mcp":{"a":{"command":["b"],"enabled":1,"enabled":true}}}`,
		"{\"mcp\":{\n \"é\":{\"command\":[\"b\",{\"x\":[}]}}}", `{"mcp":[}`, `{"mcp":{"a":{"url":true,`,
		`{"mcp":{"a":{"command":`, `{"mcp":{"a":{"enabled":`, `{"mcp":null}`, `{"mcp":{"a":{"enabled":null}}}`, `[1`, `"\u00a0\u0000\u0301'x"`,
		`{"mcp":{"a":{"command":["b"],"timeout":1e400}}}`,
	} {
		for _, agent := range []struct{ id, path string }{
			{"opencode", "~/.config/opencode/opencode.json"}, {"kilocode", "~/.config/kilo/kilo.json"},
		} {
			add(fmt.Sprintf("typed %d %s", i, agent.id), "-a "+agent.id+" get mcps --json",
				files(true, map[string]string{agent.path: doc}))
		}
	}
	for _, number := range []string{
		"1e16", "1e-7", "1.5", "0.0", "-0.0", "-0", "-1", "18446744073709551615", "18446744073709551616",
		"-9223372036854775809", "100000000000000000.5", "1.7976931348623157e308", "5e-324",
	} {
		add("float "+number, "-a opencode get mcps --json", files(true, map[string]string{
			"~/.config/opencode/opencode.json": `{"mcp":{"a":{"command":["b"],"timeout":` + number + `}}}`}))
		add("json_map float "+number, "get mcps --json", files(true, map[string]string{
			"~/.claude.json": `{"mcpServers":{"a":{"command":` + number + `}}}`}))
	}
	add("quoted", "get mcps --json", files(true, map[string]string{
		"~/.claude.json": `{"mcpServers":{"a":"\u00a0\u0007\u0301'x"}}`}))

	for _, escape := range []string{`\ud800`, `\udc00`, `\ud800\u0041`, `\u12`} {
		add("surrogate "+escape, "get mcps --json",
			files(true, map[string]string{"~/.claude.json": `{"mcpServers":{"a":{"command":"` + escape + `"}}}`}))
	}

	// A directory where a file is read: Windows refuses to open it at all.
	for name, where := range map[string]func(*sandbox) string{
		"mcp is a folder":              func(s *sandbox) string { return filepath.Join(s.Home, ".claude.json") },
		"project mcp is a folder":      func(s *sandbox) string { return filepath.Join(s.Project, ".mcp.json") },
		"agent choice is a folder":     func(s *sandbox) string { return filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json") },
		"project lock is a folder":     func(s *sandbox) string { return filepath.Join(s.Project, "skills-lock.json") },
		"claude settings are a folder": func(s *sandbox) string { return filepath.Join(s.Home, ".claude", "settings.json") },
	} {
		fixture := func(s *sandbox) {
			s.mkdir(where(s))
			s.mkdir(filepath.Join(s.Project, ".claude"))
			s.Dir = s.Project
		}
		for _, args := range []string{"get mcps", "get mcps --json -v", "-a all get sub-agents", "doctor --json", "get skills -v"} {
			add(name+" "+args, args, fixture)
		}
	}
	// A project config dir linked out of the project is not read.
	add("linked config dir", "-p get sub-agents --json", func(s *sandbox) {
		outside := filepath.Join(s.Root, "outside")
		s.write(filepath.Join(outside, "agents", "leak.md"), "---\nname: leak\n---\n")
		dirLink(s, outside, filepath.Join(s.Project, ".claude"))
		s.Dir = s.Project
	})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, c) })
	}
}

// Permission failures need unix modes.
func TestUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	// deny removes every permission and gives it back, so cleanup can delete.
	deny := func(path, content string) func(*sandbox) {
		return func(s *sandbox) {
			full := filepath.Join(s.Home, path)
			if content == "" {
				s.mkdir(full)
			} else {
				s.write(full, content)
			}
			if err := os.Chmod(full, 0); err != nil {
				s.t.Fatal(err)
			}
			s.t.Cleanup(func() { os.Chmod(full, 0o755) })
		}
	}
	fixtures := map[string]func(*sandbox){
		"mcp config":     deny(".claude.json", "{}"),
		"skill manifest": deny(".claude/skills/s/SKILL.md", "x"),
		"skills dir":     deny(".claude/skills", ""),
		"sub-agent dir":  deny(".claude/agents", ""),
		"sub-agent file": deny(".claude/agents/a.md", "x"),
	}
	for name, fixture := range fixtures {
		for _, args := range []string{"get mcps", "get mcps --json -v", "-a all get sub-agents"} {
			c := parityCase{name: name + " " + args, args: line(args), fixture: fixture}
			t.Run(c.name, func(t *testing.T) { check(t, c) })
		}
	}
}
