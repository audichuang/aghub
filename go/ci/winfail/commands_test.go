//go:build windows && winfail

package winfail

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
)

// command is one write of the CLI and the state it runs on. A new command is one
// more line in this table: every scenario reads it, and finds the files it
// writes by running it once. A command this build refuses as not ported is only
// checked to write nothing, until it is ported.
type command struct {
	name, family string
	files        map[string]string
	prep         []string     // command lines the Rust build runs to finish the old state
	seed         func(*world) // what neither files nor a command line can build
	args         string       // {id} is the provider prep added
	// follow is what a user does next: it must work on the state a killed run
	// left, as it does after a clean one.
	follow []string
}

const (
	claudeJSON = `{
  "numStartups": 3,
  "mcpServers": {
    "old": {"type": "stdio", "command": "old", "args": ["a"], "env": {"K": "值"}}
  },
  "projects": {"C:/x": {"history": []}}
}
`
	projectMCP = `{"mcpServers": {"old": {"type": "stdio", "command": "old", "args": [], "env": {}}}}
`
	codexTOML = `# top comment
model = "gpt" # trailing

[mcp_servers.old]
command = "old" # why
args = ["a"]

[profiles.p]
x = 1
`
	openCodeJSONC = `{
  // kept comment
  "theme": "x",
  "mcp": { "old": {"type": "local", "command": ["old"], "enabled": true} },
}
`
	subAgentMD   = "---\nname: existing\ndescription: d\nmodel: opus\n---\n\nBe brief.\n"
	subAgentTOML = "name = \"existing\"\ndescription = \"d\"\ndeveloper_instructions = \"Be brief.\"\nmodel = \"gpt\" # kept\n"
	skillMD      = "---\nname: pk\ndescription: 說明 pk\nlicense: MIT\n---\n\n# pk\n\nbody\n"
	settingsJSON = `{"theme":"dark","enabledPlugins":{"a@b":false},"pluginConfig":{"a@b":{"k":1}}}
`
)

var (
	claudeFiles = map[string]string{"~/.claude.json": claudeJSON}
	codexFiles  = map[string]string{"~/.codex/config.toml": codexTOML}
	source      = map[string]string{"$S/pk/SKILL.md": skillMD, "$S/pk/scripts/run.sh": "echo hi\n", "$S/pk/references/a.md": "a\n",
		"~/.claude.json": claudeJSON}
	installedSkill = []string{"add skills --from $S/pk"}
	agentsFile     = map[string]string{"$D/agents.json": `{"enabled":["claude","codex","zed"]}`}
	pluginFiles    = map[string]string{"~/.claude/settings.json": settingsJSON}
)

const addProvider = "inference add --latin-name acme --display-name Acme --format anthropic --api-base-url https://x.example/v1 --api-key sk-acme-0123456789 --model m"

// agentConfigs points three agents at the provider addProvider made.
func agentConfigs(w *world) {
	w.write("~/.claude/settings.json", `{"model":"claude-acme","env":{"ANTHROPIC_BASE_URL":"https://x.example/v1","ANTHROPIC_AUTH_TOKEN":"sk-acme-0123456789","KEEP":"é"},"z":1}`+"\n")
	w.write("~/.codex/config.toml", "model = \"m\" # keep\nmodel_provider = \"acme\"\n\n[model_providers.acme]\nname = \"Acme\"\nbase_url = \"https://x.example/v1\"\n\n[model_providers.keep]\nname = \"K\"\n")
	w.write("~/.config/opencode/opencode.json", `{
  // kept
  "provider": {
    "acme": { "options": { "baseURL": "https://x.example/v1", "apiKey": "sk-acme-0123456789" } },
    "other": { "options": { "baseURL": "https://other.example" } }
  }
}
`)
	db, err := sql.Open("sqlite", w.path("$D/"+inference.FileName))
	check(err)
	defer db.Close()
	for _, binding := range [][2]string{{"claude", "c1"}, {"codex", "acme"}} {
		_, err := db.Exec("INSERT INTO agent_provider_bindings (id, agent_id, inference_provider_id, model) VALUES (?, ?, ?, 'm')",
			binding[1], binding[0], w.id)
		check(err)
	}
}

var commands = []command{
	{name: "mcp add", family: "mcp", files: claudeFiles, args: "add mcps -n new -c npx"},
	{name: "mcp add codex toml", family: "mcp", files: codexFiles, args: "-a codex add mcps -n new -c npx"},
	{name: "mcp add opencode jsonc", family: "mcp", files: map[string]string{"~/.config/opencode/opencode.json": openCodeJSONC}, args: "-a opencode add mcps -n new -c npx"},
	{name: "mcp add project", family: "mcp", files: map[string]string{"$P/.mcp.json": projectMCP}, args: "-p add mcps -n new -c npx"},
	{name: "mcp add two agents", family: "mcp", files: map[string]string{"~/.claude.json": claudeJSON, "~/.codex/config.toml": codexTOML}, args: "-a claude,codex add mcps -n new -c npx"},
	{name: "mcp update", family: "mcp", files: claudeFiles, args: "update mcps old -c node"},
	{name: "mcp disable", family: "mcp", files: codexFiles, args: "-a codex disable mcps old"},
	{name: "mcp enable", family: "mcp", files: codexFiles, prep: []string{"-a codex disable mcps old"}, args: "-a codex enable mcps old"},
	{name: "mcp delete", family: "mcp", files: claudeFiles, args: "delete mcps old --yes"},
	{name: "mcp transfer", family: "mcp", files: claudeFiles, args: "transfer mcp --from-agent claude --name old --to codex"},
	{name: "mcp reconcile", family: "mcp", files: claudeFiles, args: "reconcile mcp --from-agent claude --name old --add codex,opencode"},

	{name: "sub-agent add", family: "subagent", files: map[string]string{"~/.claude/agents/existing.md": subAgentMD}, args: "add sub-agents -n new -d x --instruction do+it"},
	{name: "sub-agent add codex", family: "subagent", files: map[string]string{"~/.codex/agents/existing.toml": subAgentTOML}, args: "-a codex add sub-agents -n new -d x --instruction do+it"},
	{name: "sub-agent update", family: "subagent", files: map[string]string{"~/.claude/agents/existing.md": subAgentMD}, args: "update sub-agents existing -d changed"},
	{name: "sub-agent update codex", family: "subagent", files: map[string]string{"~/.codex/agents/existing.toml": subAgentTOML}, args: "-a codex update sub-agents existing -d changed"},
	{name: "sub-agent delete", family: "subagent", files: map[string]string{"~/.claude/agents/existing.md": subAgentMD}, args: "delete sub-agents existing --yes",
		follow: []string{"add sub-agents -n existing -d again --instruction x", "delete sub-agents existing --yes"}},
	{name: "sub-agent transfer", family: "subagent", files: map[string]string{"~/.claude/agents/existing.md": subAgentMD}, args: "transfer sub-agent --from-agent claude --name existing --to codex"},

	{name: "skill add", family: "skill", files: claudeFiles, args: "add skills -n new -d x"},
	{name: "skill add from", family: "skill", files: source, args: "add skills --from $S/pk"},
	{name: "skill add project", family: "skill", files: source, args: "-p add skills --from $S/pk"},
	{name: "skill update", family: "skill", files: source, prep: installedSkill, args: "update skills pk -d changed"},
	{name: "skill update project", family: "skill", files: source, prep: []string{"-p add skills --from $S/pk"}, args: "-p update skills pk -d changed"},
	// Being ported: refused for now, and picked up as soon as they are not.
	{name: "skill delete", family: "skill", files: source, prep: installedSkill, args: "delete skills pk --yes"},
	{name: "skill repair", family: "skill", files: source, prep: installedSkill, args: "repair pk --yes"},
	{name: "skill apply-update", family: "skill", files: source, prep: installedSkill, args: "apply-update skills pk"},
	{name: "source sync", family: "skill", files: source, args: "source sync o/r -g --install-missing --yes"},

	{name: "agents disable", family: "agents", files: agentsFile, args: "agents disable zed"},
	{name: "agents enable", family: "agents", files: agentsFile, args: "agents enable cursor"},

	{name: "inference add", family: "inference", prep: []string{"inference list"}, args: addProvider},
	{name: "inference update", family: "inference", prep: []string{addProvider}, args: "inference update {id} --display-name Renamed --api-key sk-new-9876543210 --model n"},
	{name: "inference delete", family: "inference", prep: []string{addProvider}, seed: agentConfigs, args: "inference delete --yes {id}"},

	// The CLI only drives claude for these; the fake claude writes settings.json.
	{name: "plugin enable", family: "plugin", files: pluginFiles, args: "plugin enable a@b"},
	{name: "plugin disable", family: "plugin", files: pluginFiles, args: "plugin disable a@b"},
	{name: "plugin install", family: "plugin", files: pluginFiles, args: "plugin install a@b"},
	{name: "plugin update", family: "plugin", files: pluginFiles, args: "plugin update a@b"},
	{name: "plugin uninstall", family: "plugin", files: pluginFiles, args: "plugin uninstall a@b"},
	{name: "plugin prune", family: "plugin", files: pluginFiles, args: "plugin prune"},
	{name: "plugin marketplace add", family: "plugin", files: pluginFiles, args: "plugin marketplace add o/y"},
	{name: "plugin marketplace remove", family: "plugin", files: pluginFiles, args: "plugin marketplace remove x"},
	{name: "plugin marketplace update", family: "plugin", files: pluginFiles, args: "plugin marketplace update"},
}

// setup writes the state c runs on.
func (w *world) setup(c command) {
	w.t.Helper()
	// The fake claude: this binary under that name.
	self, err := os.Executable()
	check(err)
	claude := filepath.Join(w.root, "bin", "claude.exe")
	if err := os.Link(self, claude); err != nil {
		data, err := os.ReadFile(self)
		check(err)
		check(os.WriteFile(claude, data, 0o755))
	}
	if c.family == "mcp" || c.family == "subagent" {
		w.sidestep()
	}
	for path, content := range c.files {
		w.write(path, content)
	}
	for _, line := range c.prep {
		if r := w.run(oracleBin, line); r.code != 0 {
			w.t.Fatalf("%s: prep %q: %s", c.name, line, r)
		}
	}
	if strings.Contains(c.args, "{id}") || c.seed != nil {
		// Not normalized: the id is needed.
		out, err := w.command(w.t.Context(), oracleBin, "inference list --json").Output()
		check(err)
		var providers []struct {
			ID string `json:"id"`
		}
		check(json.Unmarshal(out, &providers))
		w.id = providers[0].ID
	}
	if c.seed != nil {
		c.seed(w)
	}
}

// sidestep keeps the global lock file out of ~/.agents. A global MCP or
// sub-agent write also locks the home as a project, and on Windows both builds
// spell that one file two ways and wait for themselves until the timeout
// (TestGlobalWriteLock).
func (w *world) sidestep() { w.env["XDG_STATE_HOME"] = filepath.Join(w.root, "state") }

// reference is what a clean run of a command does, per build.
type reference struct {
	ported        bool
	before        tree
	rust, ours    result
	rustAfter     tree
	after         tree // this build's
	written, read []string
}

// clean runs c with nothing in the way, once per placement.
func clean(t testing.TB, r *report, c command, place ...placement) reference {
	t.Helper()
	one := func(bin string) (result, tree, tree) {
		w := newWorld(t, place...)
		defer w.close()
		w.setup(c)
		before := w.snapshot()
		out := w.run(bin, c.args)
		return out, before, w.snapshot()
	}
	var ref reference
	ref.ours, ref.before, ref.after = one(goBin)
	ref.ported = !strings.Contains(ref.ours.stderr, "not implemented in the Go build yet")
	if !ref.ported {
		if ref.ours.code != 1 || diff(ref.before, ref.after) != "" {
			r.fail(c.name+" (not ported)", "%s\n%s", ref.ours, diff(ref.before, ref.after))
		}
		r.unported = append(r.unported, c.name)
		return ref
	}
	ref.rust, _, ref.rustAfter = one(oracleBin)
	if ref.rust != ref.ours || diff(ref.rustAfter, ref.after) != "" {
		r.fail(c.name+" (clean run)", "differs from Rust\nrust %s\ngo %s\n%s", ref.rust, ref.ours, diff(ref.rustAfter, ref.after))
	}
	if ref.ours.code != 0 {
		t.Fatalf("%s does not run cleanly: %s", c.name, ref.ours)
	}
	for path, is := range ref.after {
		if is != "dir" && ref.before[path] != is {
			ref.written = append(ref.written, path)
		}
	}
	for path, is := range ref.before {
		if is != "dir" && ref.after[path] == is {
			ref.read = append(ref.read, path)
		} else if is != "dir" && ref.after[path] == "" {
			ref.written = append(ref.written, path)
		}
	}
	return ref
}

// real is the path of a snapshot name in w.
func (w *world) real(name string) string {
	head, rest, _ := strings.Cut(name, "/")
	dir := map[string]string{"~": home, "$P": w.project, "$D": w.data, "$S": w.src, "$W": w.root}[head]
	return filepath.Join(dir, filepath.FromSlash(rest))
}
