package parity

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The plugin commands answer from what `claude` prints, so both binaries get a
// fake one: this test binary under the name claude, which works on every
// platform. It replays the files in $AGHUB_FAKE_CLAUDE and logs its calls.
const fakeClaudeEnv = "AGHUB_FAKE_CLAUDE"

func init() {
	dir := os.Getenv(fakeClaudeEnv)
	if dir == "" || !strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		return
	}
	call := strings.Join(os.Args[1:], " ")
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	log.WriteString(call + "\n")
	log.Close()
	name := map[string]string{
		"plugin list --json":             "list",
		"plugin list --json --available": "available",
		"plugin marketplace list --json": "market",
	}[call]
	if text, err := os.ReadFile(filepath.Join(dir, name+".err")); err == nil {
		os.Stderr.Write(text)
		os.Exit(1)
	}
	text, _ := os.ReadFile(filepath.Join(dir, name))
	os.Stdout.Write(text)
	os.Exit(0)
}

type pluginCase struct {
	name  string
	args  []string
	says  map[string]string // the fake claude's files; <ROOT> is the sandbox
	setup func(*sandbox)
	// The Rust build lists plugins in random (HashMap) order.
	unordered bool
	noClaude  bool // the command must not run claude
}

// installFakeClaude puts the fake first on PATH.
func installFakeClaude(s *sandbox, says map[string]string) {
	dir := filepath.Join(s.Root, "claude")
	s.mkdir(dir)
	root, err := json.Marshal(s.Root)
	if err != nil {
		s.t.Fatal(err)
	}
	for name, text := range says {
		s.write(filepath.Join(dir, name), strings.ReplaceAll(text, "<ROOT>", strings.Trim(string(root), `"`)))
	}
	bin := filepath.Join(s.Root, "bin", "claude")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	os.Remove(bin) // the sandbox's own stub
	self, err := os.Executable()
	if err != nil {
		s.t.Fatal(err)
	}
	if os.Link(self, bin) != nil {
		copyExecutable(s.t, self, bin)
	}
	s.Vars[fakeClaudeEnv] = dir
	// The Go build asks git whether it reaches github.com before an add; keep
	// that off the network.
	s.Vars["HTTPS_PROXY"], s.Vars["GIT_SSH_COMMAND"] = "http://127.0.0.1:9", "false"
	if runtime.GOOS == "windows" {
		s.Vars["PATHEXT"] = ".COM;.EXE;.BAT;.CMD" // the oracle finds nothing without it
	}
	s.Vars["PATH"] = filepath.Dir(bin) + string(os.PathListSeparator) + s.Vars["PATH"]
}

func copyExecutable(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
}

// sortRows orders a listing: by id for JSON, by line for a table.
func sortRows(out string) string {
	var rows []map[string]any
	if json.Unmarshal([]byte(out), &rows) == nil {
		slices.SortFunc(rows, func(a, b map[string]any) int {
			return strings.Compare(a["id"].(string), b["id"].(string))
		})
		text, err := json.Marshal(rows)
		if err != nil {
			panic(err)
		}
		return string(text)
	}
	lines := strings.Split(out, "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// checkPlugin compares exit code, stdout and all of stderr.
func checkPlugin(t *testing.T, c pluginCase) {
	t.Helper()
	base := tempBase(t)
	one := func(name, bin string) result {
		s := newSandbox(t, base, name)
		installFakeClaude(s, c.says)
		if c.setup != nil {
			c.setup(s)
		}
		r := s.exec(bin, c.args...)
		calls, _ := os.ReadFile(filepath.Join(s.Root, "claude", "log"))
		if ran := len(calls) > 0; ran == c.noClaude {
			t.Errorf("%s %q: fake claude calls %q", name, c.args, calls)
		}
		s.wipe()
		r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
		if c.unordered {
			r.stdout = sortRows(r.stdout)
		}
		return r
	}
	want := one("o", oracleBin)
	want.stdout, want.stderr = redacted(want.stdout), redacted(want.stderr)
	got := one("g", goBin)
	if got != want {
		t.Errorf("%q differs\n--- oracle (exit %d)\n%s--- stderr\n%s--- go (exit %d)\n%s--- stderr\n%s",
			c.args, want.code, want.stdout, want.stderr, got.code, got.stdout, got.stderr)
	}
}

func encode(v any) string {
	text, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(text)
}

type obj = map[string]any

func installed(id, scope string, enabled bool, path string) obj {
	return obj{"id": id, "version": "1.2.3", "scope": scope, "enabled": enabled, "installPath": path,
		"installedAt": "2026-01-01T00:00:00Z", "lastUpdated": "2026-01-02T00:00:00Z"}
}

// A plugin cache outside the home, which on Windows is not under <ROOT>.
const cache = "<ROOT>/cached/.claude/plugins/cache/mk/"

// pluginDirs gives one plugin a skills dir in a sibling version only.
func pluginDirs(s *sandbox) {
	s.mkdir(filepath.Join(s.Root, "cached/.claude/plugins/cache/mk/sibling/2/skills"))
	s.mkdir(filepath.Join(s.Root, "cached/.claude/plugins/cache/mk/sibling/1"))
	s.mkdir(filepath.Join(s.Root, "dot", ".claude", "skills"))
	s.write(filepath.Join(s.Root, "file", "skills"), "not a directory")
}

func settingsFile(text string) func(*sandbox) {
	return func(s *sandbox) { s.write(filepath.Join(s.Home, ".claude", "settings.json"), text) }
}

// Text serde_json rejects, or reads as the wrong type.
var badJSON = []string{
	"", " \n ", "nonsense", "tru", "nul", "fals", "n", "-", "-x", "1.", "1.x", "1e", "1e+", "01", "1e999", "5", "-5", "-0", "1.5", "1e30",
	"true", "false", "null", `"text"`, `"a\tb\u00e9\ud83d\ude00"`, `"\ud800"`, `"\udc00x"`, `"\ud800\u0041"`, `"\ud800x"`, `"\q"`, `"\u12"`,
	`"\uzzzz"`, `"abc`, "\"a\tb\"", "{", "{}", "\n\n {}", "[", "[1", "[1,", "[1,]", "[1 2]", "[]x", "[] []", "{,}", "[{,}]", `[{"a" 1}]`, `[{"a":1,}]`,
	`[{a:1}]`, `[{"a":}]`, `[{"a":1 "b":2}]`, `[{"a"`, `[{"a":`, `[{"a":1`, `[{"a":1,`, "[\"\xff\"]", "[\"\\n\xffab\"]", "[\"é\xffé\"]", "[\"\xe4\xb8\"]", "\ufeff[]", strings.Repeat("[", 200),
}

func TestPlugins(t *testing.T) {
	one := []obj{installed("demo@mk", "user", true, cache+"sibling/1")}
	many := []obj{
		installed("alpha@claude-plugins-official", "user", true, "<ROOT>/dot"),
		installed("beta@https://example.com/x", "project", false, "<ROOT>/file"),
		installed("gamma@local/dir", "managed", false, "<ROOT>/nowhere"),
		installed("noat", "user", true, "<ROOT>/dot"),
		installed("@empty", "user", true, ""),
		installed("wide-中文-<&>\u2028@a@b", "local", true, ""),
		installed(strings.Repeat("long", 20)+"@mk", "user", true, "relative/path"),
	}
	scopes := []obj{
		installed("demo@mk", "user", false, cache+"sibling/1"),
		installed("demo@mk", "project", true, cache+"other/1"),
	}
	entries := `[{"id":"a@b"},{"version":1},"str",null,[],5,{"id":5},{"zz":1,"version":1,"id":2},1.5,true,{},
		{"id":"a@b","version":"1","scope":"s","enabled":"yes","installPath":"/x"},
		{"id":"a@b","version":"1","scope":"s","enabled":true,"installPath":null},
		{"id":"a@b","version":"1","scope":"s","enabled":true,"installPath":"/x","installedAt":null},
		["a@b","1","user",true],["a@b","1","user",true,"/x",null],["a@b","1","user",true,"/x","t","t",1],
		{"id":"first@m","id":"ok@m","version":"1","scope":"user","enabled":true,"installPath":"/x","extra":{"a":[1]}},
		["array@m","9","user",true,"/y"]]`

	entry := func(source any) obj {
		return obj{"pluginId": "p@m", "name": "p", "marketplaceName": "m", "source": source}
	}
	with := func(key string, value any) obj {
		e := entry("./p")
		e[key] = value
		return e
	}
	available := encode(obj{
		"installed": []any{installed("in@m", "user", true, "/x"), obj{"id": "q"}},
		"available": []any{
			obj{"pluginId": "in@m", "name": "in", "marketplaceName": "m", "source": "./p", "installCount": 5,
				"description": strings.Repeat("日本語", 30)},
			obj{"pluginId": strings.Repeat("p", 55), "name": "n", "marketplaceName": strings.Repeat("m", 29),
				"description": strings.Repeat("d", 61), "source": "s", "installCount": 12345678901},
			entry(obj{"source": "github", "repo": "a/b", "sha": "abcdef1234567890", "ref": "v1"}),
			entry(obj{"source": "github", "repo": "a/b", "ref": "v1", "sha": nil}),
			entry(obj{"source": "url", "url": "https://u", "sha": "abc"}),
			entry(obj{"source": "git-subdir", "url": "u", "path": "p", "ref": ""}),
			entry(obj{"source": "npm", "package": "@s/p", "version": "1", "registry": "r"}),
			entry(obj{"source": "npm", "package": "p"}),
			entry([]any{"github", "r", nil, nil}), entry([]any{"github", "r"}), entry([]any{"nope"}),
			entry(obj{"source": "nope"}), entry(obj{"source": "github"}), entry(obj{"source": "github", "repo": 1}),
			entry(obj{"repo": "a/b"}), entry(5), entry(nil),
			with("installCount", -1), with("installCount", 1.5), with("installCount", nil), with("installCount", "7"),
			with("installCount", 1e30), with("description", nil), with("name", 1),
			[]any{"k", "y", "d", "m", "s", 3}, []any{"k", "y", "d", "m", "s"}, []any{"k", "y", "m", "s"},
			5, obj{"name": "y"}, obj{"pluginId": "z", "name": "y", "marketplaceName": "m"},
		},
	})

	ref := func(name, source string, more obj) obj {
		out := obj{"name": name, "source": source, "installLocation": "/l/" + name}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	markets := encode([]any{
		ref("gh", "github", obj{"repo": "a/b"}),
		ref(strings.Repeat("g", 40), "git", obj{"url": "https://" + strings.Repeat("x", 60)}),
		ref("u", "url", obj{"url": "https://u/<&>", "extra": 1}),
		ref("d", "directory", obj{"path": "/d"}),
		ref("l", "local", obj{"path": "/l"}),
	})
	badMarkets := `[{"name":"a"},{"source":"github","repo":"a/b","installLocation":"/l"},
		{"name":"a","repo":"a/b","installLocation":"/l"},{"name":"a","source":"nope","installLocation":"/l"},
		{"name":"a","source":"github","installLocation":"/l"},{"name":"a","source":"github","repo":5,"installLocation":"/l"},
		{"name":"a","source":5,"installLocation":"/l"},{"name":"a","source":-1,"installLocation":"/l"},
		{"name":"a","source":true,"installLocation":"/l"},{"name":"a","source":null,"installLocation":"/l"},
		{"name":"a","source":"git","installLocation":"/l"},{"name":"a","source":"directory","installLocation":"/l"},
		{"name":5,"installLocation":"/l"},{"name":"a","source":"github","repo":"r","installLocation":null},
		{"repo":5,"source":"github","name":"a"},{"name":"a","source":"nope"},
		5,"s",null,true,[],["a","github","/x"],{},1.5,-3,{"name":{}},{"name":[]},{"name":true},
		{"name":"index","source":0,"repo":"o/r","installLocation":"/x"}]`

	var cases []pluginCase
	both := func(c pluginCase) {
		c.args = line(strings.Join(c.args, " "))
		cases = append(cases, c)
		c.name += " json"
		c.args = append(slices.Clone(c.args), "--json")
		cases = append(cases, c)
	}
	list, avail, market := line("plugin list"), line("plugin list --available"), line("plugin marketplace list")
	says := func(key, text string) map[string]string { return map[string]string{key: text} }

	both(pluginCase{name: "list empty", args: list, says: says("list", "[]")})
	both(pluginCase{name: "list one", args: list, says: says("list", encode(one)), setup: pluginDirs})
	both(pluginCase{name: "list scopes merge", args: list, says: says("list", encode(scopes)), setup: pluginDirs})
	both(pluginCase{name: "list many", args: list, says: says("list", encode(many)), setup: pluginDirs, unordered: true})
	both(pluginCase{name: "list bad entries", args: list, says: says("list", entries), unordered: true})
	both(pluginCase{name: "list verbose", args: line("-v plugin list"), says: says("list", "[]"),
		setup: settingsFile(`{"pluginConfig":5}`)})
	both(pluginCase{name: "list scope flags ignored", args: line("-p plugin list"), says: says("list", "[]")})
	both(pluginCase{name: "list all flag ignored", args: line("--all -a CLAUDE plugin list"), says: says("list", "[]")})
	for i, config := range []string{`"x"`, `[1]`, `null`, `true`, `1.5`, `{"a@b":{"k":1}}`} {
		cases = append(cases, pluginCase{name: "pluginConfig " + string(rune('a'+i)), args: line("-v plugin list"),
			says: says("list", "[]"), setup: settingsFile(`{"pluginConfig":` + config + `}`)})
	}
	for _, text := range []string{"", "{", `{"a":1},`, `{"pluginConfig":{"a":1},}`, "[1,]", "\xff", "5 5"} {
		both(pluginCase{name: "settings.json " + encode(text), args: list, says: says("list", "[]"),
			setup: settingsFile(text), noClaude: true})
	}
	both(pluginCase{name: "settings.json not an object", args: list, says: says("list", "[]"), setup: settingsFile("[]")})
	for _, text := range badJSON {
		label := encode(text[:min(len(text), 20)])
		both(pluginCase{name: "list output " + label, args: list, says: says("list", text)})
		cases = append(cases, pluginCase{name: "available output " + label, args: avail, says: says("available", text)},
			pluginCase{name: "market output " + label, args: market, says: says("market", text)})
	}
	for i, stderr := range []string{"", "plain\n", "  two\nlines \n\n", "noise\n✘ Failed to list: boom\n✘ second\n", "x ✘   \n✘ later", "✘ a\r\n", "bad \xff bytes"} {
		for key, args := range map[string][]string{"list": list, "available": avail, "market": market} {
			both(pluginCase{name: "claude fails " + key + " " + string(rune('a'+i)), args: args, says: says(key+".err", stderr)})
		}
	}

	both(pluginCase{name: "available", args: avail, says: says("available", available)})
	both(pluginCase{name: "available ignores settings", args: avail, says: says("available", "{}"), setup: settingsFile("{")})
	for _, text := range []string{"{}", "[]", "5", `"x"`, `{"installed":{},"available":5}`} {
		both(pluginCase{name: "available shape " + encode(text), args: avail, says: says("available", text)})
	}
	both(pluginCase{name: "markets empty", args: market, says: says("market", "[]")})
	both(pluginCase{name: "markets", args: market, says: says("market", markets)})
	both(pluginCase{name: "markets bad entries", args: market, says: says("market", badMarkets)})

	// Checks that come before anything runs.
	for _, args := range []string{
		"plugin install demo", "plugin install @x", "plugin install x@ --scope local", "-v plugin uninstall a --keep-data --prune",
		"plugin update demo", "plugin enable demo", "plugin disable demo --scope managed",
	} {
		cases = append(cases, pluginCase{name: args, args: line(args), noClaude: true})
	}
	cases = append(cases,
		pluginCase{name: "id with spaces", args: []string{"plugin", "install", "a b\nc"}, noClaude: true},
		pluginCase{name: "empty id", args: []string{"plugin", "enable", ""}, noClaude: true})
	for _, args := range []string{
		"plugin install demo", "plugin install a@b", "plugin uninstall a@b", "plugin update a@b", "plugin enable a@b",
		"plugin disable a@b", "plugin prune --dry-run", "plugin validate /nope", "plugin marketplace add x",
		"plugin marketplace remove x", "plugin marketplace update", "plugin marketplace update x",
		"-a codex plugin install demo", "-a all plugin list", "-a jb plugin marketplace list", "-g -p plugin list",
	} {
		cases = append(cases, pluginCase{name: "rejected " + args, args: line(args + " --json"), noClaude: true})
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkPlugin(t, c) })
	}
}
