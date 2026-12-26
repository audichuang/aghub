package parity

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
)

// line turns a command line without quoting into args.
func line(s string) []string { return strings.Fields(s) }

func TestCases(t *testing.T) {
	cases := []parityCase{
		{name: "version", args: line("--version")},
		{name: "short version before a subcommand", args: line("-V coverage")},

		{name: "agents list", args: line("agents list")},
		{name: "agents list json", args: line("agents list --json -a all -p")},
		{name: "agents list allow-list", args: line("agents list"), fixture: settings(`{"enabled":["codex","kiro","nope"]}`)},
		{name: "agents list legacy deny-list", args: line("agents list --json"), fixture: settings(`{"disabled":["claude","zed"]}`)},
		{name: "agents list empty object", args: line("agents list --json"), fixture: settings(`{}`)},
		{name: "agents list unreadable", args: line("agents list --json"),
			fixture: func(s *sandbox) { s.mkdir(filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json")) }},

		{name: "coverage", args: line("coverage")},
		{name: "coverage json", args: line("--json coverage -g")},
		{name: "coverage project", args: line("-p coverage"), fixture: inProject(".claude")},
		{name: "coverage project json", args: line("coverage --project --json"), fixture: inProject(".claude")},
		{name: "coverage env overrides", args: line("coverage"), fixture: overrides},
		{name: "coverage env overrides json", args: line("coverage --json"), fixture: overrides},
		{name: "coverage overrides sharing a dir", args: line("coverage"), fixture: func(s *sandbox) {
			for _, key := range []string{"CODEX_HOME", "GROK_HOME", "DSH_HOME"} {
				s.Vars[key] = filepath.Join(s.Root, "one")
			}
		}},
		{name: "coverage empty override is ignored", args: line("coverage"), fixture: func(s *sandbox) {
			for _, key := range agents.PathOverrideVars {
				s.Vars[key] = ""
			}
		}},
		{name: "coverage openclaw legacy home", args: line("coverage"),
			fixture: func(s *sandbox) { s.mkdir(filepath.Join(s.Home, ".moltbot")) }},
		{name: "coverage shared through a symlink", args: line("coverage"), fixture: sharedSkills((*sandbox).symlink)},
		{name: "coverage shared through link and dot-dot", args: line("coverage --json"), fixture: linkDotDot((*sandbox).symlink)},
		{name: "coverage trailing separator in CODEX_HOME", args: line("coverage"),
			fixture: func(s *sandbox) { s.Vars["CODEX_HOME"] = s.Home + "/.claude//" }},
		{name: "coverage wide CODEX_HOME", args: line("coverage"), fixture: varNamed("CODEX_HOME", wideName)},
		{name: "coverage emoji CODEX_HOME", args: line("coverage"), fixture: varNamed("CODEX_HOME", emojiName)},
		// The Windows oracle asks for known folders, not these variables.
		{name: "coverage profile variables elsewhere", args: line("coverage"), fixture: func(s *sandbox) {
			for _, key := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
				s.Vars[key] = filepath.Join(s.Root, "elsewhere", key)
			}
		}},
		{name: "coverage trailing separator in HOME", args: line("coverage"), unixOnly: true,
			fixture: func(s *sandbox) { s.Vars["HOME"] = s.Home + "//" }},
		{name: "coverage wide HOME", args: line("coverage"), unixOnly: true, fixture: varNamed("HOME", wideName)},
		{name: "coverage emoji HOME", args: line("coverage"), unixOnly: true, fixture: varNamed("HOME", emojiName)},

		{name: "no project root", args: line("coverage -p --json")},
		{name: "no project root, text", args: line("-p get skills")},
		{name: "lock file alone is a root", args: line("-p coverage --json"), fixture: func(s *sandbox) {
			s.write(filepath.Join(s.Project, "skills-lock.json"), "{}")
			s.Dir = filepath.Join(s.Project, "a/b")
			s.mkdir(s.Dir)
		}},
		{name: "lock directory is not a root", args: line("-p coverage --json"), fixture: func(s *sandbox) {
			s.mkdir(filepath.Join(s.Project, "skills-lock.json"))
			s.Dir = s.Project
		}},
	}
	// Junctions are how Windows users link skill dirs without privileges; they
	// do not exist elsewhere, so these are not listed (and skipped) there.
	if runtime.GOOS == "windows" {
		cases = append(cases,
			parityCase{name: "coverage shared through a junction", args: line("coverage"), fixture: sharedSkills((*sandbox).junction)},
			parityCase{name: "coverage shared through junction and dot-dot", args: line("coverage --json"), fixture: linkDotDot((*sandbox).junction)},
		)
	}
	cases = append(cases,
		parityCase{name: "renamed binary help", args: line("coverage -h"), fixture: renamed},
		parityCase{name: "renamed binary group help", args: line("agents"), fixture: renamed},
	)
	// Every marker of every agent makes a project root.
	for _, marker := range agents.ProjectMarkers() {
		cases = append(cases, parityCase{name: "marker " + marker, args: line("-p coverage --json"), fixture: inProject(marker)})
	}
	// Argument and scope handling shared by all commands.
	for _, args := range []string{
		"-a bogus get skills --json", "-a bogus get skills", "--agent=bogus coverage", "-ag coverage",
		"-g -p coverage", "-g -p coverage --json", "-p --all inference list",
		"coverage --all --json", "-a CLAUDE coverage --all", "-a jb coverage --all", "-a=claude coverage --all --json",
		"-a a,b coverage --json", "-a claude,codex coverage --json", "-a claude,claude describe mcps x --json",
		"-a all,codex get skills --json", "-a , get skills --json",
		"-a all describe mcps x --json", "-a all -p add mcps --name x --command y --json", "-a all check skills",
		"-a all repair -p --json", "prune-lock -a all --json",
		"--all add mcps --name x --command y --json", "--all -a claude,codex delete mcps x --json",
		"--all repair --json", "migrate --all --json", "--all apply-update skills x --json",
		"-p get mcps --json", "-p -a claude,codex get mcps --json", "-p repair --json", "source diff x -p --json",
		"source sync x --json", "source install x --json", "source sync x --all --json",
		"source accept-rename a b --all --json", "-p skill-usage --json", "skill-usage --all",
		"-a all transfer skill --from-agent claude --name x --to codex --all --json",
		"reconcile mcp --from-agent claude --name x --all --json", "plugin list -a codex --json",
		"plugin list -a claude,codex --json",
		// usage errors: exit 2
		"", "agents", "source", "plugin marketplace", "--nope", "--nope -V", "coverage -V", "coverage --version",
		"coverage extra", "-- coverage", "agents bogus", "help bogus", "get", "get bogus", "get Skill",
		"get skills mcps", "check mcps", "enable skills x", "delete skills", "apply-update skills",
		"apply-update skills x --outdated", "add skills --name x --command a --url b", "add skills --name -x",
		"add skills --timeout abc", "source list --ref x", "source sync", "source diff x --ref a --git-ref b",
		"-g -g coverage --json -p", "coverage -g -g", "-gg coverage", "--json --json coverage -p",
		"-a claude -a codex coverage", "-a -g coverage", "-a --json coverage", "--json=true coverage",
		"--global=false coverage", "transfer skill --name x", "transfer skill --from-agent nope --name x --to codex",
		"reconcile skill --from-agent claude --name x --add codex,bogus", "plugin install x --scope bogus",
		"inference add --format nope --latin-name a --display-name b --api-base-url c",
		// a flag may repeat across levels; the deeper value wins
		"-g coverage -g", "-a claude coverage -a codex", "-a bogus coverage -a claude", "-a claude coverage -a bogus",
		"coverage --", "-a all coverage",
	} {
		cases = append(cases, parityCase{name: "args " + args, args: line(args)})
	}
	cases = append(cases,
		parityCase{name: "empty agent", args: []string{"-a", "", "coverage", "--json"}},
		parityCase{name: "padded agent", args: []string{"-a", " claude ", "coverage", "--all"}},
		parityCase{name: "spaced list", args: []string{"-a", "claude, codex", "coverage", "--json"}},
	)

	// agents.json follows serde_json: what it accepts, and every message.
	for _, text := range []string{
		`{"ENABLED":[]}`, `{"Disabled":["codex"]}`, `{"enabled":null,"disabled":["codex"]}`,
		`[]`, `[["codex"]]`, `[null,["codex"]]`, `[null,null,null]`, `[[],]`, `[[] []]`, `[`, `[[]`,
		`{"x":{"y":[1,-2.5e+3,true,false,null,"\ud800"]},"enabled":["co\u0064ex"]}`,
		`{"enabled":["\ud83d\ude00","\n"]}`,
		`{"enabled":[],"enabled":["codex"]}`, "{\"enabled\":null,\n\"enabled\" }",
		`{"enabled":[null]}`, `{"disabled":[null]}`, `{"enabled":["\ud800"]}`, `{"enabled":["\udc00"]}`,
		`{"enabled":["\ud800\n"]}`, `{"enabled":["\ud800\u0041"]}`, `{"enabled":["\u12"]}`, `{"enabled":["\q"]}`,
		"{\"enabled\":[\"a\tb\"]}", "{\"x\":\"a\tb\"}", `{"x":"\q"}`, `{"x":"abc`,
		`{`, "", "  \n ", "null", "nul", "true", "5", "-7", "-0", "1.5", "1e30", "1.5e-7", "0.00001", "18446744073709551616", "1e999", "01", "-", "1.", "1e", "-l", "-\r", "1e+",
		"\ufeff{}", `"a\"b"`, `{"enabled":"x"}`, `{"enabled":true}`, `{"enabled":{}}`, `{"enabled":[5]}`,
		`{"enabled":[["a"]]}`, `{} junk`, `{}{}`, `{,}`, `{"a":1,}`, `{"a" 1}`, `{a:1}`, `{"a":1 "b":2}`,
		`{"a":}`, `{"a":[1,]}`, `{"a":[1 2]}`, `{"a":{1:2}}`, `{"a":[}`, `{"a":-x}`, "{\n\n  \"enabled\": 1\n}",
		`{"enabled":[],`, `{"enabled":["a",`, `{"enabled":["a",]}`, `{"enabled":["a" "b"]}`, "\xff",
	} {
		cases = append(cases, parityCase{name: fmt.Sprintf("agents.json %q", text),
			args: line("agents list --json"), fixture: settings(text)})
	}

	// Words a greedy flag takes, and paths that may not be empty.
	const transfer = "transfer skill --from-agent claude --name x"
	for _, args := range []string{
		transfer + " --to=codex cursor", transfer + " --to codex bogus", transfer + " extra --to codex",
		transfer + " --to codex -a claude cursor", transfer + " --to codex -- cursor",
		"plugin marketplace add x y", "plugin marketplace add --sparse a x", "plugin marketplace add x --sparse=a b",
		"plugin marketplace add x --sparse a -a claude b",
		// The bare --write-result differs on purpose (#116): TestWriteResultDefaultPath.
		"check skills --write-result=",
		"add mcps --name x --command c --from=",
	} {
		cases = append(cases, parityCase{name: "args " + args, args: line(args)})
	}
	// The wording of usage errors: tips, value lists and the usage line, which
	// shows the arguments already given.
	for _, args := range []string{
		"-g", "agents -g", "doctor x", "describe skills", "describe skills a b", "get skills --bogus",
		"get skills --jso", "get skills --hel", "get -x", "coverage -x", "coverage -gx", "get skillz",
		"doctr", "a", "agents lst", "agents zzz", "agents -- list", "-- zzz", "help agents lst", "help help x",
		"--verify-links doctor", "get --name", "check skills --check-remot", "check --write-result --bogus",
		"check --write-result=a --write-result", "add --name x -g", "add --universal", "add --universa",
		"add skills -u a -c b --name x", "add mcps --timeout=-5", "add mcps --timeout=", "add mcps --timeout 99999999999999999999",
		"apply-update skills --outdated x -g", "apply-update", "apply-update -y --json=1", "transfer skill",
		"transfer skill --to", "transfer skill --to a,b", "source accept-rename --yes a", "inference add --latin-name x -g",
		"inference add --format BAD", "reconcile skill --add codex,,x", "plugin install x --scope glob",
		"plugin install --scope=", "coverage -v --json=1", "-v --json=1 coverage", "-g --version=1", "-g=1 coverage",
		"-a x -a y coverage --nope", "-a x -a y coverage", "get bogus --nope", "get bogus -g", "describe -a -- skills",
		"-ga codex get skills --json", "-vga codex coverage --json", "get skills -a=", "-a= coverage", "-a a -a b source", "-a a -a b get",
		"-a a -a b source --", "-a a -a b coverage -h",
	} {
		cases = append(cases, parityCase{name: "usage " + args, args: line(args)})
	}
	cases = append(cases,
		parityCase{name: "usage empty resource", args: []string{"get", ""}},
		parityCase{name: "usage non-ascii flag", args: []string{"get", "-中"}},
		parityCase{name: "usage renamed binary", args: line("agents -g"), fixture: renamed},
	)
	for i, args := range [][]string{
		{"-a", "x\xff", "coverage"}, {"describe", "skills", "x\xff"}, {"get", "s\xff"}, {"get\xff"}, {"get", "-\xffa"},
		{"get", "-g\xff"}, {"get", "--x\xff"}, {"plugin", "install", "x", "--scope=\xff"}, {"add", "mcps", "--timeout=\xff"},
		{"transfer", "skill", "--to=\xff"},
	} {
		cases = append(cases, parityCase{name: fmt.Sprintf("not UTF-8 %d", i), args: args, unixOnly: true})
	}
	cases = append(cases, parityCase{name: "empty plugin path", args: []string{"plugin", "validate", ""}})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, c) })
	}
}

func settings(json string) func(*sandbox) {
	return func(s *sandbox) { s.write(filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json"), json) }
}

// inProject makes the project a root through marker and runs inside it.
func inProject(marker string) func(*sandbox) {
	return func(s *sandbox) {
		if filepath.Ext(marker) == ".json" || filepath.Ext(marker) == ".jsonc" {
			s.write(filepath.Join(s.Project, marker), "{}")
		} else {
			s.mkdir(filepath.Join(s.Project, marker))
		}
		s.Dir = s.Project
	}
}

// overrides points every agent home variable somewhere else.
func overrides(s *sandbox) {
	for _, key := range agents.PathOverrideVars {
		s.Vars[key] = filepath.Join(s.Root, "env", strings.ToLower(key))
	}
}

// wideName and emojiName are unusual directory names; they need not exist.
var (
	wideName = "中文目錄 Ａｱ á e\u00adf x\u200by ☰ a\tb"
	// One glyph per line, so each width is pinned on its own.
	emojiName = "q\n" + strings.Join([]string{
		"👨\u200d👩\u200d👧", "🏳\ufe0f\u200d🌈", "🏳\u200d🌈", "❤\ufe0f\u200d🔥", "👨\u200dx", "中\u200d中",
		"❤", "❤\ufe0f", "a\ufe0f", "#\ufe0f\u20e3", "⌚\ufe0e", "👍🏽", "☝🏽", "x🏽", "🇹🇼🇯", "👩🏽\u200d💻",
		"©\ufe0f", "\U0001F6D8", "\u17d8", "क्ष",
	}, "|\n") + "|\n/z"
)

// varNamed points key at &lt;root&gt;/name.
func varNamed(key, name string) func(*sandbox) {
	return func(s *sandbox) { s.Vars[key] = s.Root + "/" + name }
}

type linker func(s *sandbox, target, link string)

// sharedSkills makes Kiro's skills dir a link to Claude's.
func sharedSkills(link linker) func(*sandbox) {
	return func(s *sandbox) {
		s.mkdir(filepath.Join(s.Home, ".claude/skills"))
		link(s, filepath.Join(s.Home, ".claude/skills"), filepath.Join(s.Home, ".kiro/skills"))
	}
}

// linkDotDot puts ".." after a link, where the OS and a lexical pass disagree
// (on Windows the OS itself collapses it lexically).
func linkDotDot(link linker) func(*sandbox) {
	return func(s *sandbox) {
		s.mkdir(filepath.Join(s.Home, ".claude/inner"))
		link(s, filepath.Join(s.Home, ".claude/inner"), filepath.Join(s.Root, "link"))
		s.Vars["GROK_HOME"] = s.Root + "/link/.."
	}
}

func renamed(s *sandbox) { s.Program = "renamed-cli" }
