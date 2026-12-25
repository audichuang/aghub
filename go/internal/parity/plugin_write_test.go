package parity

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The mutating plugin commands only drive `claude`, so this second fake answers
// by argv, one reply per call, and can write into the home as claude would.
const writerClaudeEnv = "AGHUB_FAKE_CLAUDE_WRITER"

type reply struct {
	Out, Err string
	Fail     bool
	Write    string // appended to ~/.claude/settings.json
}

func init() {
	dir := os.Getenv(writerClaudeEnv)
	if dir == "" || !strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		return
	}
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	script := map[string][]reply{}
	text, err := os.ReadFile(filepath.Join(dir, "script.json"))
	check(err)
	check(json.Unmarshal(text, &script))
	argv, err := json.Marshal(os.Args[1:])
	check(err)
	past, _ := os.ReadFile(filepath.Join(dir, "log"))
	seen := 0
	for _, line := range strings.Split(string(past), "\n") {
		if line == string(argv) {
			seen++
		}
	}
	check(os.WriteFile(filepath.Join(dir, "log"), append(past, append(argv, '\n')...), 0o644))
	// Always exit: falling through would run the CLI again, which runs claude.
	var r reply
	if replies := script[strings.Join(os.Args[1:], " ")]; len(replies) > 0 {
		r = replies[min(seen, len(replies)-1)]
	}
	if r.Write != "" {
		path := filepath.Join(os.Getenv("HOME"), ".claude", "settings.json")
		check(os.MkdirAll(filepath.Dir(path), 0o755))
		old, _ := os.ReadFile(path)
		check(os.WriteFile(path, append(old, r.Write...), 0o644))
	}
	os.Stdout.WriteString(r.Out)
	os.Stderr.WriteString(r.Err)
	if r.Fail {
		os.Exit(1)
	}
	os.Exit(0)
}

type writeCase struct {
	name     string
	args     []string
	script   map[string][]reply
	settings string
	linked   bool // settings.json is a link into a dotfiles folder
	unixOnly bool
}

// tree is every file under the home and the sandbox with its mode and content.
func (s *sandbox) tree() string {
	var out []string
	for _, root := range []string{s.Root, filepath.Join(s.Home, ".claude")} {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() && (path == filepath.Join(s.Root, "bin") || path == filepath.Join(s.Root, "claude")) {
				return fs.SkipDir
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			line := s.normalize(path) + " " + info.Mode().String()
			if info.Mode().IsRegular() {
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				line += " " + s.normalize(string(content))
			}
			out = append(out, line)
			return nil
		})
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), "\n")
}

func checkPluginWrite(t *testing.T, c writeCase) {
	t.Helper()
	if c.unixOnly && runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	base := tempBase(t)
	one := func(name, bin string) (result, string, string) {
		s := newSandbox(t, base, name)
		installFakeClaude(s, nil)
		delete(s.Vars, fakeClaudeEnv)
		dir := filepath.Join(s.Root, "claude")
		s.Vars[writerClaudeEnv] = dir
		s.write(filepath.Join(dir, "script.json"), encode(c.script))
		if c.settings != "" {
			settingsFile(c.settings)(s)
		}
		if c.linked {
			// In the home: on Windows the sandbox root is on another drive.
			path, target := filepath.Join(s.Home, ".claude", "settings.json"), filepath.Join(s.Home, "dotfiles.json")
			if err := os.Rename(path, target); err != nil {
				t.Fatal(err)
			}
			s.symlink(target, path)
		}
		if runtime.GOOS != "windows" {
			if !strings.HasPrefix(s.Vars["HOME"], base) {
				t.Fatal("HOME is not temporary: ", s.Vars["HOME"])
			}
			which := exec.Command("/bin/sh", "-c", "command -v claude")
			which.Env = []string{"PATH=" + s.Vars["PATH"]}
			out, err := which.Output()
			if got := strings.TrimSpace(string(out)); err != nil || got != filepath.Join(s.Root, "bin", "claude") {
				t.Fatalf("claude on PATH is %q (%v), not the fake", got, err)
			}
		}
		r := s.exec(bin, c.args...)
		calls, _ := os.ReadFile(filepath.Join(dir, "log"))
		tree := s.tree()
		s.wipe()
		r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
		return r, s.normalize(string(calls)), tree
	}
	want, wantCalls, wantTree := one("o", oracleBin)
	got, gotCalls, gotTree := one("g", goBin)
	want.stdout, want.stderr = redacted(want.stdout), redacted(want.stderr)
	if got != want {
		t.Errorf("%q differs\n--- oracle (exit %d)\n%s--- stderr\n%s--- go (exit %d)\n%s--- stderr\n%s",
			c.args, want.code, want.stdout, want.stderr, got.code, got.stdout, got.stderr)
	}
	if wantCalls == "" && !strings.Contains(want.stderr, "settings.json") {
		t.Errorf("%q: the oracle never ran the fake claude: %s", c.args, want.stderr)
	}
	if gotCalls != wantCalls {
		t.Errorf("%q: claude calls differ\n--- oracle\n%s--- go\n%s", c.args, wantCalls, gotCalls)
	}
	if gotTree != wantTree {
		t.Errorf("%q: files differ\n--- oracle\n%s\n--- go\n%s", c.args, wantTree, gotTree)
	}
}

func TestPluginWrites(t *testing.T) {
	const (
		list    = "plugin list --json"
		markets = "plugin marketplace list --json"
		kept    = `{"theme":"dark", "pluginConfig":{"a@b":{"k":1}},"enabledPlugins":{}}` + "\n"
	)
	says := func(out string) reply { return reply{Out: out} }
	fails := reply{Err: "noise\n✘ Failed to do it: boom\n", Fail: true}
	plain := reply{Err: "  two\nlines \xe4\xb8 \xff\xfe\n\n", Fail: true}
	touched := reply{Write: "// claude was here\n"}
	installedAt := func(scope string) reply { return says(encode([]obj{installed("a@b", scope, true, "/p/é")})) }
	market := func(names ...string) reply {
		rows := []obj{}
		for _, name := range names {
			rows = append(rows, obj{"name": name, "source": "github", "repo": "o/" + name, "installLocation": "/l/" + name})
		}
		return says(encode(rows))
	}

	var cases []writeCase
	add := func(args string, script map[string][]reply) {
		cases = append(cases, writeCase{name: args, args: line(args), script: script, settings: kept})
	}
	named := func(name, args string, script map[string][]reply) {
		add(args, script)
		cases[len(cases)-1].name += " " + name
	}

	scopes := map[string]string{"": "user", " --scope global": "user", " --scope project": "project",
		" --scope local": "local", " --scope managed": "managed"}
	for flag, cli := range scopes {
		for _, verb := range []string{"install", "update"} {
			add("plugin "+verb+" a@b"+flag, map[string][]reply{list: {installedAt(cli)},
				"plugin " + verb + " a@b --scope " + cli: {touched}})
		}
		add("plugin uninstall a@b"+flag, nil)
		add("plugin prune"+flag, map[string][]reply{"plugin prune --scope " + cli + " -y": {says("  Removed 2\n\n")}})
		add("plugin marketplace add o/x"+flag, map[string][]reply{markets: {market("a"), market("a", "x")}})
		explicit := ""
		if flag != "" {
			explicit = " --scope " + cli
		}
		for _, verb := range []string{"enable", "disable"} {
			add("plugin "+verb+" a@b"+flag, map[string][]reply{list: {installedAt("user")},
				"plugin " + verb + " a@b" + explicit: {touched}})
		}
	}
	for _, verb := range []string{"install", "update"} {
		call := "plugin " + verb + " a@b --scope user"
		args := "-v plugin " + verb + " a@b"
		named("fails", args, map[string][]reply{call: {fails}})
		named("fails plainly", args, map[string][]reply{call: {plain}})
		named("not listed", args, map[string][]reply{list: {says("[]")}})
		named("other scope", args, map[string][]reply{list: {installedAt("local")}})
		named("list fails after", args, map[string][]reply{list: {fails}})
		named("list unreadable", args, map[string][]reply{list: {says("nonsense")}})
		named("list skips", args, map[string][]reply{list: {says(`[{"id":"a@b"}]`)}})
	}
	// Only claude writes settings.json here. The one writer of our own,
	// plugins.UpdateSettings, has no command; its tests are in that package.
	for _, verb := range []string{"install", "enable", "disable"} {
		scope := map[string]string{"install": " --scope user"}[verb]
		named("linked settings", "plugin "+verb+" a@b", map[string][]reply{list: {installedAt("user")}, "plugin " + verb + " a@b" + scope: {touched}})
		cases[len(cases)-1].linked = true
	}
	for _, flags := range []string{"--keep-data", "--prune", "--keep-data --prune"} {
		add("plugin uninstall a@b "+flags, nil)
	}
	named("fails", "plugin uninstall a@b", map[string][]reply{"plugin uninstall a@b --scope user -y": {fails}})
	for _, verb := range []string{"enable", "disable"} {
		args := "-v plugin " + verb + " a@b"
		named("list fails", args, map[string][]reply{list: {fails}})
		named("fails", args, map[string][]reply{list: {says("[]")}, "plugin " + verb + " a@b": {fails}})
		named("reload fails", args, map[string][]reply{list: {says("[]"), fails}, "plugin " + verb + " a@b": {touched}})
		named("not installed", args, map[string][]reply{list: {says("[]")}})
		for _, settings := range []string{"{", "[]", `{"pluginConfig":5}`} {
			cases = append(cases, writeCase{name: args + " settings " + settings, args: line(args),
				script: map[string][]reply{list: {says("[]")}}, settings: settings})
		}
	}

	add("plugin prune --dry-run", map[string][]reply{"plugin prune --scope user -y --dry-run": {says("Nothing to prune\n")}})
	named("silent", "plugin prune", map[string][]reply{"plugin prune --scope user -y": {says(" \n\t\u00a0\n")}})
	named("fails", "plugin prune", map[string][]reply{"plugin prune --scope user -y": {plain}})

	add("plugin validate some/plugin", nil)
	add("plugin validate ../é/中", map[string][]reply{"plugin validate ../é/中": {says("claude prose is dropped\n")}})
	named("fails", "plugin validate x", map[string][]reply{"plugin validate x": {{Err: "✘ bad\n✘ worse\n", Fail: true}}})
	cases = append(cases, writeCase{name: "validate not UTF-8", args: []string{"plugin", "validate", "a\xff\xfeb"}, unixOnly: true},
		writeCase{name: "validate spaces", args: []string{"plugin", "validate", "a b"}})

	add("plugin marketplace add o/x --sparse .claude-plugin plugins", map[string][]reply{markets: {market(), market("x")}})
	add("plugin marketplace add o/x --sparse=a --sparse b c", map[string][]reply{markets: {market(), market("x")}})
	add("plugin marketplace add o/x --sparse a b --scope local", map[string][]reply{markets: {market(), market("x")}})
	named("no new entry", "plugin marketplace add o/x", map[string][]reply{markets: {market("a")}})
	named("first list fails", "plugin marketplace add o/x", map[string][]reply{markets: {fails}})
	named("fails", "plugin marketplace add o/x", map[string][]reply{markets: {market()},
		"plugin marketplace add o/x --scope user": {fails}})
	named("second list fails", "plugin marketplace add o/x", map[string][]reply{markets: {market(), fails}})
	add("plugin marketplace remove x", map[string][]reply{"plugin marketplace remove x": {touched}})
	named("fails", "plugin marketplace remove x", map[string][]reply{"plugin marketplace remove x": {fails}})
	add("plugin marketplace update", nil)
	add("plugin marketplace update x", nil)
	cases = append(cases, writeCase{name: "update empty name", args: []string{"plugin", "marketplace", "update", ""}},
		writeCase{name: "remove empty name", args: []string{"plugin", "marketplace", "remove", ""}},
		writeCase{name: "add empty source", args: []string{"plugin", "marketplace", "add", ""},
			script: map[string][]reply{markets: {market()}}})
	named("fails", "plugin marketplace update", map[string][]reply{"plugin marketplace update": {fails}})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkPluginWrite(t, c) })
	}
	// clap refuses these before claude runs.
	for _, args := range [][]string{
		{"plugin", "install", "a\xff@b"}, {"plugin", "marketplace", "add", "a\xff"},
		{"plugin", "marketplace", "remove", "a\xff"}, {"plugin", "marketplace", "update", "a\xff"},
		{"plugin", "marketplace", "add", "x", "--sparse", "a\xff"},
	} {
		t.Run("not UTF-8 "+strings.Join(args[1:len(args)-1], " "), func(t *testing.T) {
			check(t, parityCase{args: args, unixOnly: true})
		})
	}
}
