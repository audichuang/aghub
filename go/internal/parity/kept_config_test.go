package parity

// Intentional difference: where the Rust build rewrites an MCP config, and with
// it drops comments, blank lines, key order and spelling, the Go build changes
// the entry of the server only. treeDiff is the one place that allows for it.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/format"
)

// treeBreak stands for a line break inside a file of a tree, so that a file is
// one line and can still be read back.
const treeBreak = "\u2424"

var (
	treeFile = regexp.MustCompile(`^(.+?) (-[rwx-]{9}) (.*)$`)
	mcpStep  = regexp.MustCompile(`\bmcps?\b`)
)

// configDialects maps "folder/file" of every MCP config to its dialect.
func configDialects() map[string]*agents.Dialect {
	out := map[string]*agents.Dialect{}
	add := func(path, root string, d *agents.Dialect) {
		if d == nil || path == "" {
			return
		}
		parent := filepath.Base(filepath.Dir(path))
		if filepath.Dir(path) == root {
			parent = "" // directly in the home or project
		}
		out[parent+"/"+filepath.Base(path)] = d
	}
	for _, d := range agents.All {
		if d.MCPGlobalPath != nil {
			path := d.MCPGlobalPath()
			if strings.HasSuffix(filepath.ToSlash(path), "/.claude.json") {
				add(path, filepath.Dir(path), d.MCP)
			} else {
				add(path, "", d.MCP)
			}
		}
		if d.MCPProjectPath != nil {
			root := filepath.Join(string(filepath.Separator), "p")
			add(d.MCPProjectPath(root), root, d.MCP)
		}
	}
	return out
}

func dialectAt(path string) *agents.Dialect {
	parts := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	if len(parts) < 2 {
		return nil
	}
	parent, base := parts[len(parts)-2], parts[len(parts)-1]
	if strings.HasSuffix(parent, ">") || parent == "home" || parent == "proj" {
		parent = ""
	}
	return configDialects()[parent+"/"+base]
}

// trees is what a step found and left.
type trees struct{ before, after string }

func byPath(tree string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(tree, "\n") {
		if m := treeFile.FindStringSubmatch(line); m != nil {
			out[m[1]] = line
		}
	}
	return out
}

// treeDiff is empty when Go left the files the oracle left. An MCP config that
// command writes may differ in bytes if the parsed content is the same; not
// where the oracle would have kept the file as it was. Later steps may find the
// difference, but no other command may touch such a file.
func treeDiff(command string, want, got trees) string {
	if want.after == got.after {
		return ""
	}
	diff := lineDiff(want.after, got.after)
	w, g, w0, g0 := byPath(want.after), byPath(got.after), byPath(want.before), byPath(got.before)
	wants, gots := strings.Split(want.after, "\n"), strings.Split(got.after, "\n")
	if len(wants) != len(gots) {
		return diff
	}
	for i := range wants {
		if wants[i] == gots[i] {
			continue
		}
		x, y := treeFile.FindStringSubmatch(wants[i]), treeFile.FindStringSubmatch(gots[i])
		if x == nil || y == nil || x[1] != y[1] || x[2] != y[2] {
			return diff
		}
		path := x[1]
		d := dialectAt(path)
		if d == nil {
			return diff
		}
		if w0[path] == w[path] && g0[path] == g[path] {
			continue // compared by the step that wrote it
		}
		if !mcpStep.MatchString(command) || !format.Same(d, unbroken(x[3]), unbroken(y[3])) {
			return diff
		}
		if w0[path] == g0[path] {
			before := ""
			if m := treeFile.FindStringSubmatch(w0[path]); m != nil {
				before = unbroken(m[3])
			}
			layout := strings.Contains(before, "//") || strings.Contains(before, "/*") ||
				strings.Contains(before, "\n\n") || strings.Contains(before, "\r\n\r\n")
			toml := strings.HasSuffix(path, ".toml")
			if before == "" || format.Settled(d, before) && (toml || !layout) {
				return "the oracle loses nothing here, so the bytes must be equal\n" + diff
			}
		}
	}
	return ""
}

func unbroken(content string) string { return strings.ReplaceAll(content, treeBreak, "\n") }

// The allowance must not hide a real difference.
func TestTreeDiffStillFails(t *testing.T) {
	file := func(text string) string {
		return "<HOME>/.codex/config.toml -rw-r--r-- " + strings.ReplaceAll(text, "\n", treeBreak)
	}
	const old = "# note\nx = 1\n[mcp_servers.a]\ncommand = \"a\"\n"
	const rust = "x = 1\n\n[mcp_servers.a]\ncommand = \"b\"\n"
	for _, c := range []struct {
		name, command, before, want, got string
		ok                               bool
	}{
		{"comments kept", "update mcps a", old, rust, strings.Replace(old, "\"a\"", "\"b\"", 1), true},
		{"wrong value", "update mcps a", old, rust, old, false},
		{"lost key", "update mcps a", old, rust, "[mcp_servers.a]\ncommand = \"b\"\n", false},
		{"lost server", "update mcps a", old, rust, "x = 1\n", false},
		{"unreadable", "update mcps a", old, rust, "x = \n", false},
		{"another command", "inference bind", old, rust, strings.Replace(old, "\"a\"", "\"b\"", 1), false},
		{"nothing to keep", "update mcps a", "[mcp_servers.a]\ncommand = \"a\"\n", "[mcp_servers.a]\ncommand = \"b\"\n", "[mcp_servers.a]\ncommand = 'b'\n", false},
	} {
		diff := treeDiff(c.command, trees{file(c.before), file(c.want)}, trees{file(c.before), file(c.got)})
		if (diff == "") != c.ok {
			t.Errorf("%s: %q", c.name, diff)
		}
	}
}

var commentedConfigs = map[string]struct{ path, content string }{
	"codex":    {".codex/config.toml", "# c1\nmodel = 'm' # c2\n\n# c3\n[z]\nb = 0x10\na = 1_000 # c4\n\n# c5\n[mcp_servers.old] # c6\n# c7\ncommand = 'old' # c8\nstartup_timeout_sec = 20 # c9\n\n[mcp_servers.web]\nurl = 'http://h' # c10\n\n# c11\n"},
	"grok":     {".grok/config.toml", "# c1\n[cli]\nx = 0x1 # c2\n\n# c3\n[mcp_servers.old]\ncommand = 'old' # c4\ncwd = '/x' # c5\n\n# c6\n[mcp_servers.web]\nurl = 'http://h' # c7\n\n[y]\n# c8\n"},
	"mistral":  {".vibe/config.toml", "# c1\nmodel = 'm' # c2\n\n# c3\n[[mcp_servers]]\nname = 'old' # c4\ntransport = 'stdio'\ncommand = 'old' # c5\ncwd = '/x'\n\n# c6\n[[mcp_servers]]\ntransport = 'http'\nname = 'web'\nurl = 'http://h' # c7\n\n[y]\n# c8\n"},
	"hermes":   {".hermes/config.yaml", "# c1\nmodel:   'm' # c2\nmcp_servers: # c3\n  # c4\n  old: # c5\n    command: 'old' # c6\n    cwd: /x\n\n  # c7\n  web:\n    url: \"http://h\" # c8\n\n# c9\nz: 0x10\n# c10\n"},
	"claude":   {".claude.json", "// c1\n{\n  \"n\" : 1.0, // c2\n\n  \"mcpServers\": {\n    // c3\n    \"old\": {\"command\": \"old\"}, // c4\n\n    /* c5 */\n    \"web\": {\"url\": \"http://h\", \"x\": 1} // c6\n\n  }\n}\n"},
	"opencode": {".config/opencode/opencode.json", "{\n  // c1\n  \"theme\": \"x\",\n\n  \"mcp\": {\n    // c2\n    \"old\": {\"type\": \"local\", \"command\": [\"old\"], \"cwd\": \"/x\"}, // c3\n    // c4\n    \"web\": {\"type\": \"remote\", \"url\": \"http://h\"}\n  }\n}\n"},
	"openclaw": {".openclaw/openclaw.json", "{\n  // c1\n  \"agents\": {},\n\n  \"mcp\": {\"servers\": {\n    // c2\n    \"old\": {\"command\": \"old\", \"cwd\": \"/x\"}, // c3\n    // c4\n    \"web\": {\"url\": \"http://h\"}\n  }}\n}\n"},
}

var comment = regexp.MustCompile(`(#|//|/\*) c\d+`)

// Every write on a commented file ends with the values the oracle has, and the
// Go build keeps the comments, the blank lines and the line endings.
func TestCommentedConfigs(t *testing.T) {
	for id, seed := range commentedConfigs {
		for _, newline := range []string{"\n", "\r\n"} {
			content := strings.ReplaceAll(seed.content, "\n", newline)
			fixture := writeSeeded(map[string]string{seed.path: content})
			name := id
			if newline != "\n" {
				name += " CRLF"
			}
			t.Run(name, func(t *testing.T) {
				a := "-a " + id + " "
				list := a + "get mcps --json"
				if id == "opencode" {
					list = a + "get mcps old --json" // Rust lists its servers in random order
				}
				runScenario(t, scenario{fixture: fixture, steps: []string{
					a + "add mcps -n new -c run+x -e K=v", a + "update mcps old -c other+b", a + "disable mcps old", a + "enable mcps old",
					a + "update mcps web -u http://i --header A:b", list, a + "delete mcps new --yes",
					a + "delete mcps old --yes --json", a + "add mcps -n z -u http://z", a + "delete mcps web --yes", a + "delete mcps z --yes",
					a + "add mcps -n again -c run",
				}})
				s := newSandbox(t, tempBase(t), "k")
				defer s.wipe()
				fixture(s)
				read := func() string {
					data, err := os.ReadFile(filepath.Join(s.Home, filepath.FromSlash(seed.path)))
					if err != nil {
						t.Fatal(err)
					}
					return string(data)
				}
				for _, args := range []string{"add mcps -n new -c run -e K=v", "delete mcps new --yes"} {
					if r := s.exec(goBin, words(a+args)...); r.code != 0 {
						t.Fatalf("%s: %+v", args, r)
					}
				}
				if got := read(); got != content {
					t.Errorf("adding and deleting a server left\n%s\nof\n%s", got, content)
				}
				for _, args := range []string{"add mcps -n new -c run", "update mcps old -c other+b", "disable mcps old", "enable mcps old", "update mcps web -u http://i"} {
					s.exec(goBin, words(a+args)...) // some agents have no toggle
					got := read()
					for _, c := range comment.FindAllString(content, -1) {
						if !strings.Contains(got, c+newline) && !strings.Contains(got, c+" */") {
							t.Errorf("%s lost %q:\n%s", args, c, got)
						}
					}
					if strings.Count(got, newline) != strings.Count(got, "\n") {
						t.Errorf("%s mixed the line endings: %q", args, got)
					}
				}
			})
		}
	}
}

// The same through the server the desktop app uses, project files included.
func TestAPICommentedConfigs(t *testing.T) {
	seeds := map[string]string{
		// Servers as sections and on lines of [mcp_servers], which toml allows together.
		"@.codex/config.toml": "# c1\nmodel = 'm' # c2\n\n# c3\n[mcp_servers.old]\ncommand = 'old' # c4\n# [mcp_servers.parked]\n# command = 'p'\n\n[mcp_servers]\ndb = { command = 'db' } # c5\nweb.url = 'http://h'\n",
		"@.mcp.json":          commentedConfigs["claude"].content,
	}
	for _, seed := range commentedConfigs {
		seeds[seed.path] = seed.content
	}
	var calls []apiCall
	for _, id := range []string{"codex", "grok", "mistral", "hermes", "claude", "opencode", "openclaw"} {
		at := "/agents/" + id + "/mcps"
		calls = append(calls,
			send("POST "+at, `{"name":"new","transport":{"type":"stdio","command":"run","args":["x"],"env":{"K":"v"}}}`),
			send("PUT "+at+"/old", `{"transport":{"type":"stdio","command":"other","args":["b"]}}`),
			send("PUT "+at+"/web", `{"name":"web2","transport":{"type":"streamable_http","url":"http://i"}}`),
			send("POST "+at+"/old/disable", ""), send("POST "+at+"/old/enable", ""),
			get(at+"/web2"), send("DELETE "+at+"/new?confirm=true", ""),
			send("PUT "+at+"/old", `{"name":"old 2"}`), send("PUT "+at+"/old%202", `{"name":"old"}`), send("DELETE "+at+"/old?confirm=true", ""),
		)
	}
	for _, id := range []string{"codex", "claude"} {
		at := "/agents/" + id + "/mcps"
		const project = "?scope=project&project_root={PROJ}"
		calls = append(calls,
			send("POST "+at+project, `{"name":"new","transport":{"type":"stdio","command":"run"}}`),
			send("PUT "+at+"/old"+project, `{"name":"old2"}`), send("PUT "+at+"/web"+project, `{"name":"web2"}`),
			send("DELETE "+at+"/old2"+project+"&confirm=true", ""), get(at+"/web2"+project))
	}
	runAPICase(t, apiCase{name: "commented configs", seed: seededFiles(seeds), calls: calls})
}
