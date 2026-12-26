package parity

// Write commands: each scenario runs a sequence on one binary, then on the
// other, and compares what every step printed and the files it left.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

type scenario struct {
	name    string
	fixture func(*sandbox)
	steps   []string // one command line each; "+" stands for a space in a value
	done    func()   // after a binary's steps, before the profile is wiped
}

// tempName is a temp file named in an I/O error; its suffix is random.
var tempName = regexp.MustCompile(`\.tmp(-aghub-\d+-\w+|[A-Za-z0-9]{6}\b)`)

var tableFill = regexp.MustCompile(`(─| )(?:─| )+`)

type step struct {
	result
	tree trees
}

// words is the arguments of a step; "" stands for an empty value.
func words(line string) []string {
	out := strings.Fields(line)
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], "+", " ")
		if out[i] == `""` {
			out[i] = ""
		}
	}
	return out
}

// tree is every file the sandbox holds, with its mode and content.
func (s *sandbox) writeTree() string {
	s.t.Helper()
	var lines []string
	for _, root := range append([]string{s.Root}, leftovers()...) {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil // absent, or unreadable by design
			}
			if path == filepath.Join(s.Root, "bin") {
				return filepath.SkipDir
			}
			// A connection the server has yet to close leaves these, and they
			// vanish while being listed.
			if name := entry.Name(); strings.HasPrefix(name, inference.FileName) &&
				(strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm")) {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			line := s.normalize(path) + " " + info.Mode().String()
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				target, _ := os.Readlink(path)
				line += " -> " + s.normalize(target)
			case info.Mode()&fs.ModeIrregular != 0: // a junction
				target, _ := os.Readlink(path)
				line += " => " + s.normalize(target)
			case info.Mode().IsRegular():
				content, _ := os.ReadFile(path)
				// Anything that is not a database is compared by its bytes.
				if strings.HasPrefix(entry.Name(), inference.FileName) && strings.HasPrefix(string(content), "SQLite format 3") {
					content = []byte(databaseRows(s.t, path))
				}
				line += " " + strings.ReplaceAll(s.normalize(string(content)), "\n", treeBreak)
			}
			lines = append(lines, strings.ReplaceAll(line, s.normalize(s.Home), "<HOME>"))
			return nil
		})
		if err != nil {
			s.t.Fatal(err)
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func runScenario(t *testing.T, sc scenario) {
	t.Helper()
	base := tempBase(t)
	one := func(name, bin string) []step {
		s := newSandbox(t, base, name)
		s.mkdir(filepath.Join(s.Project, ".git"))
		// The project root marker: without one "-p" only tests the refusal.
		s.mkdir(filepath.Join(s.Project, ".claude"))
		if sc.fixture != nil {
			sc.fixture(s)
		}
		var out []step
		before := s.writeTree()
		for _, command := range sc.steps {
			// "@" runs the step inside the project.
			s.Dir = s.Home
			if rest, ok := strings.CutPrefix(command, "@"); ok {
				command, s.Dir = rest, s.Project
			}
			r := s.exec(bin, words(command)...)
			r.stdout, r.stderr = s.printed(r.stdout), s.printed(r.stderr)
			if tempName.MatchString(r.stdout) { // the longer name widens a table's column
				r.stdout = tableFill.ReplaceAllString(r.stdout, "$1")
			}
			r.stdout, r.stderr = tempName.ReplaceAllString(r.stdout, ".tmpXXXXXX"), tempName.ReplaceAllString(r.stderr, ".tmpXXXXXX")
			after := s.writeTree()
			out = append(out, step{r, trees{before, after}})
			before = after
		}
		if sc.done != nil {
			sc.done()
		}
		s.wipe()
		return out
	}
	want := one("o", oracleBin)
	got := one("g", goBin)
	if os.Getenv(baseVar) != "" && slices.ContainsFunc(want, func(s step) bool { return strings.Contains(s.stderr, "Access is denied. (os error 5)") }) {
		// Rust does not wait out a scanner that holds a file; ask it once more,
		// without the project the first run left.
		if err := os.RemoveAll(filepath.Join(base, "o")); err != nil {
			t.Fatal(err)
		}
		want = one("o", oracleBin)
	}
	if os.Getenv("PDUMP") != "" {
		for i, command := range sc.steps {
			t.Logf("DUMP %d %q exit %d\n%s%s\n%s", i, command, want[i].code, want[i].stdout, want[i].stderr, want[i].tree.after)
		}
	}
	for i, command := range sc.steps {
		w, g := want[i], got[i]
		// Rust cannot rename a file onto a path past MAX_PATH; Go can. Only the
		// cases ci/parity-skips.txt names under windows-long may end here.
		if strings.Contains(os.Getenv("AGHUB_CI_SKIPS"), "windows-long") && w.code != 0 && g.code == 0 && strings.Contains(w.stderr, "(os error 3)") {
			t.Skip("known Rust defect: cannot replace a file past MAX_PATH")
		}
		if g.code != w.code || g.stdout != w.stdout || g.stderr != w.stderr {
			t.Errorf("step %d %q:\n--- oracle exit %d\n%s%s\n--- go exit %d\n%s%s", i, command,
				w.code, w.stdout, w.stderr, g.code, g.stdout, g.stderr)
		}
		if diff := treeDiff(command, w.tree, g.tree); diff != "" {
			t.Fatalf("step %d %q: files differ\n%s", i, command, diff)
		}
		if t.Failed() {
			return // later steps only repeat the difference
		}
	}
}

func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var out []string
	for _, line := range w {
		if !slices.Contains(g, line) {
			out = append(out, "oracle "+line)
		}
	}
	for _, line := range g {
		if !slices.Contains(w, line) {
			out = append(out, "go     "+line)
		}
	}
	return strings.Join(out, "\n")
}

// mcpLife drives one agent's MCP config through every single-agent write.
func mcpLife(agent, scope string) []string {
	at := ""
	if scope == "-p" {
		at = "@"
	}
	var out []string
	for _, command := range []string{
		"add mcps -n one -c npx+-y+pkg -e K=v",
		"add mcps -n one -c npx",
		"add mcps -n two -u http://example.com/mcp --header X-Key:abc --json",
		"add mcps -n three -u http://example.com/sse -t sse",
		"add mcps -n four -c run --timeout 5",
		"update mcps one -c node+server.js",
		"update mcps one -e K=w --json",
		"update mcps one --timeout 7",
		"update mcps two -u http://example.com/other",
		"update mcps two -t sse --json",
		"update mcps two -c run",
		"update mcps missing -c run",
		"disable mcps one",
		"enable mcps one --json",
		"disable mcps missing",
		"delete mcps one",
		"delete mcps one --json",
		"delete mcps one --yes",
		"delete mcps one --yes --json",
		"delete mcps missing",
		"delete mcps two --yes --dry-run --json",
		"delete mcps two --yes -v",
	} {
		out = append(out, at+"-a "+agent+" "+scope+" "+command)
	}
	return out
}

func subAgentLife(agent, scope string) []string {
	at := ""
	if scope == "-p" {
		at = "@"
	}
	var out []string
	for _, command := range []string{
		"add sub-agents -n Code+Reviewer -d reviews+code --instruction Be+strict.",
		"add sub-agents -n Code+Reviewer -d again --instruction x",
		"add sub-agents -n code-reviewer -d collides --instruction x",
		"add sub-agents -n two -d second --instruction line --json",
		"add sub-agents -n ../.. -d bad --instruction x",
		"update sub-agents two -d changed",
		"update sub-agents two --instruction new+body --json -v",
		"update sub-agents missing -d x",
		"delete sub-agents two",
		"delete sub-agents two --json",
		"delete sub-agents two --yes -v",
		"delete sub-agents two --yes --json",
		"delete sub-agents missing",
		"delete sub-agents two --yes --all-agents",
		"delete sub-agents Code+Reviewer --yes --json",
	} {
		out = append(out, at+"-a "+agent+" "+scope+" "+command)
	}
	return out
}

func readOnly(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
}

const claudeSeed = `{
  // kept comment
  "theme": "dark",
  "mcpServers": {
    "old": {"type": "stdio", "command": "old", "args": ["a"], "env": {}, "alwaysAllow": ["x"]},
    "web": {"type": "http", "url": "http://h", "oauth": {"id": 1}}
  },
  "projects": {"/x": {"history": []}}
}
`

// settledSeed has nothing Rust rewrites next to another server, so a file behind
// a link, which treeDiff does not know for a config, ends up the same.
var settledSeed = strings.Replace(claudeSeed, `"env": {}, `, "", 1)

const codexSeed = `# top comment
model = "gpt" # trailing

[mcp_servers.old]
command = "old" # why
args = ["a"]
startup_timeout_sec = 20

[mcp_servers.web]
url = "http://h"
bearer_token_env_var = "TOKEN"

[profiles.p]
x = 1
`

// readOnlyDir fails every create in dir; cleanup makes it removable again.
func readOnlyDir(s *sandbox, path string) {
	s.mkdir(path)
	testhome.Restrict(s.t, path, 0o555)
}

func writeSeeded(files map[string]string) func(*sandbox) {
	return func(s *sandbox) {
		for path, content := range files {
			root := s.Home
			if rest, ok := strings.CutPrefix(path, "@"); ok {
				root, path = s.Project, rest
			}
			s.write(filepath.Join(root, filepath.FromSlash(path)), content)
		}
	}
}

func writeScenarios() []scenario {
	var out []scenario
	for _, d := range agents.All {
		id := string(d.ID)
		out = append(out, scenario{name: "mcp " + id, steps: mcpLife(id, "-g")},
			scenario{name: "mcp project " + id, steps: mcpLife(id, "-p")})
		if d.SubAgents != nil {
			out = append(out, scenario{name: "sub-agent " + id, steps: subAgentLife(id, "-g")},
				scenario{name: "sub-agent project " + id, steps: subAgentLife(id, "-p")})
		} else {
			out = append(out, scenario{name: "sub-agent " + id, steps: subAgentLife(id, "-g")[:2]})
		}
	}

	seeds := writeSeeded(map[string]string{".claude.json": claudeSeed, ".codex/config.toml": codexSeed})
	edits := []string{
		"add mcps -n new -c run", "update mcps old -c other+b", "update mcps web -u http://i",
		"disable mcps old", "enable mcps old", "update mcps old -e K=v", "delete mcps web --yes",
	}
	for _, id := range []string{"claude", "codex"} {
		var steps []string
		for _, e := range edits {
			steps = append(steps, "-a "+id+" "+e)
		}
		out = append(out, scenario{name: "native fields " + id, fixture: seeds, steps: steps})
	}

	dialects := map[string]struct{ path, content string }{
		"opencode": {".config/opencode/opencode.json", "{\n  // c\n  \"theme\": \"x\",\n  \"mcp\": {\"old\": {\"type\": \"local\", \"command\": [\"old\"], \"cwd\": \"/x\"}}\n}\n"},
		"openclaw": {".openclaw/openclaw.json", "{\n  // c\n  \"agents\": {},\n  \"mcp\": {\"servers\": {\"old\": {\"command\": \"old\", \"cwd\": \"/x\"}}}\n}\n"},
		"grok":     {".grok/config.toml", "# c\n[cli]\nx = 1\n\n[mcp_servers.old]\ncommand = \"old\" # why\ncwd = \"/x\"\n"},
		"mistral":  {".vibe/config.toml", "# c\nmodel = \"m\"\n\n[[mcp_servers]]\nname = \"old\"\ntransport = \"stdio\"\ncommand = \"old\"\ncwd = \"/x\"\n"},
		"hermes":   {".hermes/config.yaml", "# c\nmodel: m\nmcp_servers:\n  old:\n    command: old\n    cwd: /x\n"},
	}
	for id, seed := range dialects {
		out = append(out, scenario{name: "native fields " + id, fixture: writeSeeded(map[string]string{seed.path: seed.content}), steps: []string{
			"-a " + id + " add mcps -n new -c run", "-a " + id + " update mcps old -c other+b", "-a " + id + " disable mcps old",
			"-a " + id + " enable mcps old", "-a " + id + " delete mcps new --yes", "-a " + id + " delete mcps old --yes",
		}})
	}

	out = append(out, scenario{name: "update refusals", steps: []string{
		"add mcps -n s -c run", "add mcps -n h -u http://h",
		"update mcps s --header A:b", "update mcps s -t sse", "update mcps s -c run --header A:b", "update mcps s -c run -t sse",
		"update mcps s -c +", "update mcps s -u +", "update mcps s -u http://x -e A=b", "update mcps s --timeout 0",
		"update mcps h -e A=b", "update mcps h -t nope --json", "update mcps h -u +", "update mcps h --timeout 0 --json",
		"update mcps h --header A:b -v", "update mcps h -c run", "update mcps h -u http://y -t sse", "update mcps h",
	}})

	for name, content := range map[string]string{"empty": "", "blank": " \n", "null": "null", "array": "[]",
		"broken": "{", "servers not an object": `{"mcpServers": 1}`} {
		out = append(out, scenario{name: "claude config " + name, fixture: writeSeeded(map[string]string{".claude.json": content}),
			steps: []string{"add mcps -n a -c run", "delete mcps a", "delete mcps a --yes"}})
	}

	out = append(out,
		scenario{name: "flag refusals", steps: []string{
			"add mcps -c run",
			"add mcps -n a",
			"add mcps -n a -c run --instruction x",
			"add mcps -n a -c +",
			"add mcps -n a -c + --json",
			"add mcps -n a -u +",
			"add mcps -n a -c run --header A:b",
			"add mcps -n a -u http://h -e A=b",
			"add mcps -n a -u http://h -t nope",
			"add mcps -n a -c run -t nope",
			"add mcps -n a -c run --timeout 0",
			"add mcps -n a --header A:b",
			"add mcps -n a -e A=b",
			"add mcps -n a -c run --header bad -e bad",
			"add mcps -n a -c run -e =v",
			"add mcps -n a -u http://h --header +:v",
			"add mcps -n a -c run --universal --json",
			"update mcps a --instruction x",
			"update mcps a -c +",
			"update mcps a -u +",
			"update mcps a -t sse",
			"update mcps a --header A:b",
			"update mcps a -u http://h -e A=b",
			"update mcps a -c run --header A:b",
			"update mcps a -c run -t sse",
			"update mcps a --timeout 0",
			"update mcps a --header bad",
			"add sub-agents -n a -d b --instruction c --universal",
			"add sub-agents -n a -c run",
			"add sub-agents -n a -u http://h",
			"add sub-agents -n a -t sse",
			"add sub-agents -n a -t streamable-http",
			"add sub-agents -n a --header A:b",
			"add sub-agents -n a -e A=b",
			"add sub-agents -n a --timeout 3",
			"add sub-agents -n a --from x",
			"add sub-agents -n a --author x",
			"add sub-agents -n a --version x",
			"add sub-agents -n a --tools x",
			"add sub-agents",
			"add sub-agents -n a",
			"add sub-agents -n a -d b",
			"update sub-agents a -c run",
			"update sub-agents a -u x",
			"update sub-agents a -t sse",
			"update sub-agents a --header A:b",
			"update sub-agents a -e A=b",
			"update sub-agents a --timeout 3",
			"update sub-agents a --author x",
			"update sub-agents a --version x",
			"update sub-agents a --tools x",
			"update sub-agents a",
			"--all add mcps -n a -c run",
			"-p add mcps -n a -c run",
			"--all -a claude,codex add sub-agents -n a",
			"-a claude,codex delete sub-agents a --json",
			"-a claude,codex update sub-agent a -d x",
			"-a claude,codex --all add mcps -n a -c run",
			"-a claude,codex -p add mcps -n a -c run",
			"-a all add mcps -n a -c run",
			"-v add mcps -n a -c run",
			"-v update mcps a -c other",
			"-v disable mcps a",
			"-v delete mcps a",
			"-v delete mcps a --yes",
			"-v --json add mcps -n a",
		}},
		scenario{name: "lists", steps: []string{
			"-a claude,codex,cursor add mcps -n a -c run",
			"-a claude,codex add mcps -n a -c run",
			"-a claude,codex add mcps -n a -c other --json",
			"-a claude,claude add mcps -n b -c run --json",
			"-a claude,codex add mcps -c run",
			"-a claude,codex add mcps -n c",
			"-a claude,codex add mcps -n c -c run --timeout 3",
			"-a claude,codex add mcps -n c -u http://h -t sse",
			"-a claude,codex add mcps -n c -c run --header bad",
			"-a claude,jetbrains-ai,pi add mcps -n c -c run",
			"-a claude,codex update mcps a -c other -v",
			"-a claude,codex update mcps missing -c other --json",
			"-a claude,codex update mcps a -t sse",
			"-a claude,codex update mcps a -u http://h",
			"-a claude,codex disable mcps a",
			"-a claude,codex enable mcps a --json",
			"-a claude,codex delete mcps a",
			"-a claude,codex delete mcps a --json",
			"-a claude,codex delete mcps a --yes -v",
			"-a claude,codex delete mcps a --yes",
			"-a claude delete mcps b --yes",
		}},
		scenario{name: "lists sharing a project file", steps: []string{
			"@-a claude,copilot -p add mcps -n a -c run -v",
			"@-a claude,copilot -p add mcps -n a -c run --json",
			"@-a claude,copilot -p add mcps -n a -c other",
			"@-a claude -p delete mcps a",
			"@-a claude -p delete mcps a --yes",
			"@-a copilot -p delete mcps a --yes --json",
			"@-a claude,copilot -p delete mcps a",
			"@-a claude,copilot -p disable mcps a",
			"@-a claude,copilot -p enable mcps a",
			"@-a claude,copilot -p delete mcps a --yes -v",
		}},
		scenario{name: "transfer and reconcile mcp", steps: []string{
			"add mcps -n a -c run -e K=v",
			"-a cursor add mcps -n a -c different",
			"transfer mcp --from-agent claude --name a --to codex opencode -v",
			"transfer mcp --from-agent claude --name a --to codex codex --json",
			"transfer mcp --from-agent claude --name a --to cursor gemini",
			"transfer mcp --from-agent claude --name a --to jetbrains-ai pi --json",
			"transfer mcp --from-agent claude --name missing --to codex",
			"transfer mcp --from-agent claude --name a --to claude",
			"-p transfer mcp --from-agent claude --name a --to codex",
			"reconcile mcp --from-agent claude --name a",
			"reconcile mcp --from-agent claude --name a --add gemini --remove gemini",
			"reconcile mcp --from-agent claude --name a --add gemini --dry-run",
			"reconcile mcp --from-agent claude --name a --add gemini --dry-run --json",
			"reconcile mcp --from-agent claude --name a --add gemini,kiro -v",
			"reconcile mcp --from-agent claude --name a --remove codex",
			"reconcile mcp --from-agent claude --name a --remove codex --json",
			"reconcile mcp --from-agent claude --name a --remove codex,codex --yes -v",
			"reconcile mcp --from-agent claude --name a --remove codex --yes",
			"reconcile mcp --from-agent claude --name a --add cursor --remove claude --yes",
			"reconcile mcp --from-agent claude --name a --add codex --remove claude --yes --json",
			"reconcile mcp --from-agent claude --name a --add zed",
			"-p reconcile mcp --from-agent claude --name a --add zed",
			"-p reconcile mcp --from-agent claude --name a",
		}},
		scenario{name: "reconcile mcp on a shared project file", steps: []string{
			"@-a claude -p add mcps -n a -c run",
			"@-p reconcile mcp --from-agent claude --name a --remove copilot",
			"@-p reconcile mcp --from-agent claude --name a --remove claude --yes",
			"@-p reconcile mcp --from-agent claude --name a --add copilot --remove claude --yes",
			"@-p reconcile mcp --from-agent claude --name a --add codex --remove copilot --yes",
			"@-p reconcile mcp --from-agent codex --name a --add cursor --remove claude,copilot --yes -v",
			"@-p transfer mcp --from-agent cursor --name a --to claude copilot --json",
		}},
		scenario{name: "reconcile mcp with unmanaged fields", fixture: seeds, steps: []string{
			"reconcile mcp --from-agent claude --name old --add cursor --remove claude",
			"reconcile mcp --from-agent claude --name old --add cursor --remove claude --yes",
			"reconcile mcp --from-agent codex --name web --add cursor --remove codex --yes",
			"reconcile mcp --from-agent claude --name old --add cursor",
			"transfer mcp --from-agent codex --name old --to gemini",
		}},
		scenario{name: "a failed copy keeps the source", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".cursor", "mcp.json"), "{}")
			readOnly(s.t, filepath.Join(s.Home, ".cursor", "mcp.json"))
		}, steps: []string{
			"add mcps -n a -c run",
			"reconcile mcp --from-agent claude --name a --add cursor,gemini --remove claude --yes -v",
			"reconcile mcp --from-agent claude --name a --add cursor --remove claude --yes --json",
			"-a cursor add mcps -n z -c run",
			"-a claude,cursor add mcps -n y -c run",
		}},
		scenario{name: "transfer and reconcile sub-agents", steps: []string{
			"add sub-agents -n rev -d reviews --instruction body",
			"transfer sub-agent --from-agent claude --name rev --to codex opencode -v",
			"transfer sub-agent --from-agent claude --name rev --to codex codex --json",
			"-a opencode update sub-agents rev -d other",
			"transfer sub-agent --from-agent claude --name rev --to opencode",
			"transfer sub-agent --from-agent claude --name rev --to zed pi",
			"transfer sub-agent --from-agent claude --name missing --to codex",
			"reconcile sub-agent --from-agent claude --name rev",
			"reconcile sub-agent --from-agent claude --name rev --remove codex",
			"reconcile sub-agent --from-agent claude --name rev --remove codex --yes -v",
			"reconcile sub-agent --from-agent claude --name rev --add codex --remove claude --yes --json -v",
			"reconcile sub-agent --from-agent codex --name rev --add claude",
			"reconcile sub-agent --from-agent codex --name rev --add claude --remove codex,opencode --yes",
			"@-p add sub-agents -n rev -d reviews --instruction body",
			"@-p reconcile sub-agent --from-agent claude --name rev --add codex --remove claude --yes",
		}},
		scenario{name: "codex sub-agent with unmanaged fields", fixture: writeSeeded(map[string]string{
			".codex/agents/x.toml": "name = \"x\"\ndescription = \"d\"\ndeveloper_instructions = \"i\"\nmodel = \"m\" # keep\n",
		}), steps: []string{
			"-a codex update sub-agents x -d new",
			"reconcile sub-agent --from-agent codex --name x --add claude --remove codex",
			"reconcile sub-agent --from-agent codex --name x --add claude --remove codex --yes",
			"reconcile sub-agent --from-agent codex --name x --add claude",
			"-a codex delete sub-agents x --yes",
		}},
		scenario{name: "extra frontmatter", fixture: writeSeeded(map[string]string{
			".claude/agents/x.md": "---\nname: x\ndescription: d\ntools: Read, Grep\nmodel: opus # why\n---\n\nbody\n",
		}), steps: []string{
			"-a claude update sub-agents x -d new",
			"reconcile sub-agent --from-agent claude --name x --add codex --remove claude --yes",
			"reconcile sub-agent --from-agent claude --name x --add opencode --remove claude --yes",
			"transfer sub-agent --from-agent opencode --name x --to claude",
		}},
		// Deleting one rewrites every sibling under its sanitized name.
		scenario{name: "sibling rewritten on delete", fixture: writeSeeded(map[string]string{
			".claude/agents/file-name.md": "---\nname: Other Name\ndescription: d\n# note\nmodel: opus\n---\n\nbody\n",
			".claude/agents/gone.md":      "---\nname: gone\n---\n\nbye\n",
			".claude/agents/kept.md":      "---\n# lost\nmodel: opus\nname: kept\n---\n\nbody\n",
		}), steps: []string{"delete sub-agents gone --yes -v", "get sub-agents --json"}},
		scenario{name: "a failed save restores the sub-agent", fixture: func(s *sandbox) {
			dir := filepath.Join(s.Home, ".claude", "agents")
			s.write(filepath.Join(dir, "keep.md"), "---\nname: keep\n---\n\nk\n")
			s.write(filepath.Join(dir, "gone.md"), "---\nname: gone\n---\n\ng\n")
			readOnly(s.t, filepath.Join(dir, "keep.md"))
		}, steps: []string{
			"delete sub-agents gone --yes -v",
			"delete sub-agents gone --yes --json",
			"update sub-agents keep -d x",
		}},
		scenario{name: "a leftover tombstone", fixture: writeSeeded(map[string]string{
			".claude/agents/gone.md":            "---\nname: gone\n---\n\ng\n",
			".claude/agents/gone.md.aghub-tomb": "old",
		}), steps: []string{"delete sub-agents gone", "delete sub-agents gone --yes"}},
		scenario{name: "read-only mcp config", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".claude.json"), claudeSeed)
			readOnly(s.t, filepath.Join(s.Home, ".claude.json"))
		}, steps: []string{
			"add mcps -n a -c run", "update mcps old -c b --json", "disable mcps old", "delete mcps old --yes -v",
		}},
	)
	// Two files of one name: removing it must not write one back from the other.
	codexTwin := "name = \"x\"\ndeveloper_instructions = \"b\"\ndescription = "
	markdownTwin := "---\nname: x\n# cmt\nzz: {a: 1}\n---\n\nb\n"
	for id, seed := range map[string]map[string]string{
		"codex":    {".codex/agents/x.toml": codexTwin + "\"x\"\n", ".codex/agents/x2.toml": codexTwin + "\"x2\"\n"},
		"claude":   {".claude/agents/x.md": markdownTwin, ".claude/agents/x2.md": markdownTwin},
		"opencode": {".config/opencode/agents/x.md": markdownTwin, ".config/opencode/agents/x2.md": markdownTwin},
	} {
		out = append(out, scenario{name: "same-named sub-agents " + id, fixture: writeSeeded(seed), steps: []string{
			"-a " + id + " delete sub-agents x", "-a " + id + " update sub-agents x -d new -v",
			"-a " + id + " -v delete sub-agents x --yes --json", "-a " + id + " get sub-agents --json",
		}})
	}

	edit := []string{"add mcps -n a -c run", "delete mcps old --yes"}
	out = append(out,
		scenario{name: "symlinked mcp config keeps its mode", fixture: func(s *sandbox) {
			target := filepath.Join(s.Home, "dot", "claude.json")
			s.write(target, settledSeed)
			if err := os.Chmod(target, 0o600); err != nil {
				s.t.Fatal(err)
			}
			s.symlink(target, filepath.Join(s.Home, ".claude.json"))
		}, steps: edit},
		scenario{name: "dangling mcp config link", fixture: func(s *sandbox) {
			s.symlink(filepath.Join(s.Home, "gone.json"), filepath.Join(s.Home, ".claude.json"))
		}, steps: edit},
		scenario{name: "hard-linked mcp config", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".claude.json"), settledSeed)
			if err := os.Link(filepath.Join(s.Home, ".claude.json"), filepath.Join(s.Home, "twin.json")); err != nil {
				s.t.Fatal(err)
			}
		}, steps: edit},
		scenario{name: "hard links are one backing", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".claude.json"), `{"mcpServers":{"a":{"command":"run"}}}`)
			s.mkdir(filepath.Join(s.Home, ".cursor"))
			if err := os.Link(filepath.Join(s.Home, ".claude.json"), filepath.Join(s.Home, ".cursor", "mcp.json")); err != nil {
				s.t.Fatal(err)
			}
		}, steps: []string{
			"delete mcps a --yes",
			"reconcile mcp --from-agent claude --name a --remove cursor --yes",
			"-a claude,cursor delete mcps a --yes --json",
		}},
		scenario{name: "linked sub-agent dirs", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".claude", "agents", "x.md"), "---\nname: x\ndescription: d\n---\n\nbody\n")
			s.symlink(filepath.Join(s.Home, ".claude", "agents"), filepath.Join(s.Home, ".config", "opencode", "agents"))
		}, steps: []string{
			"reconcile sub-agent --from-agent claude --name x --remove opencode",
			"reconcile sub-agent --from-agent claude --name x --add opencode --remove claude --yes",
			"reconcile sub-agent --from-agent claude --name x --remove claude,opencode --yes -v",
		}},
		scenario{name: "sub-agent behind a link", fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Home, "elsewhere.md"), "mine")
			s.symlink(filepath.Join(s.Home, "elsewhere.md"), filepath.Join(s.Home, ".claude", "agents", "x.md"))
			s.symlink(s.Home, filepath.Join(s.Project, ".claude", "agents"))
		}, steps: []string{
			"add sub-agents -n x -d d --instruction i",
			"@-p add sub-agents -n y -d d --instruction i",
			"@-p delete sub-agents y --yes",
		}},
	)

	// The fixtures take away unix write permission.
	if runtime.GOOS != "windows" {
		out = append(out,
			// The failed temp file is named in the error.
			scenario{name: "read-only config directories", fixture: func(s *sandbox) {
				s.write(filepath.Join(s.Home, ".codex", "config.toml"), codexSeed)
				readOnlyDir(s, filepath.Join(s.Home, ".codex"))
				s.write(filepath.Join(s.Home, ".claude", "agents", "src.md"), "---\nname: src\ndescription: d\n---\n\nb\n")
				readOnlyDir(s, filepath.Join(s.Home, ".claude", "agents"))
				readOnlyDir(s, filepath.Join(s.Home, ".config", "opencode", "agents"))
			}, steps: []string{
				"-a codex -v add mcps -n n2 -c run",
				"-a codex -v add mcps -n n2 -c run --json",
				"-a codex delete mcps old --yes",
				"add sub-agents -n a -d d --instruction i",
				"add sub-agents -n a -d d --instruction i --json",
				"-a claude,codex add sub-agents -n a -d d --instruction i",
				"-a claude,codex add sub-agents -n a -d d --instruction i --json",
				"-a codex add sub-agents -n a -d d --instruction i",
				"-a codex add mcps -n a -c run",
				"add mcps -n a -c run",
				"transfer mcp --from-agent claude --name a --to codex",
				"transfer mcp --from-agent claude --name a --to codex --json",
				"reconcile mcp --from-agent claude --name a --add codex --remove claude --yes",
				"transfer sub-agent --from-agent claude --name src --to opencode codex -v",
				"reconcile sub-agent --from-agent claude --name src --add opencode,codex --remove claude --yes --json",
				"delete sub-agents src --yes",
			}},
		)
	}
	return out
}

func TestWriteScenarios(t *testing.T) {
	for _, sc := range writeScenarios() {
		t.Run(sc.name, func(t *testing.T) { runScenario(t, sc) })
	}
}

// Another process holds the lock: the refusal is the retryable one.
func TestWriteLockBusy(t *testing.T) {
	var held *lock.Guard
	release := func() {
		if held != nil {
			held.Release()
		}
	}
	defer release()
	// Released before the wipe: Windows cannot delete a locked file.
	runScenario(t, scenario{name: "busy", done: release, fixture: func(s *sandbox) {
		var err error
		if held, err = lock.Acquire("parity", lock.Project(s.Home)); err != nil {
			s.t.Fatal(err)
		}
	}, steps: []string{"--json add mcps -n a -c run"}})
}
