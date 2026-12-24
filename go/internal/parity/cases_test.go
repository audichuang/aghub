package parity

import (
	"path/filepath"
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
		{name: "agents list unreadable", args: line("agents list --json"), unixOnly: true,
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
		{name: "coverage shared through a symlink", args: line("coverage"), unixOnly: true, fixture: func(s *sandbox) {
			s.mkdir(filepath.Join(s.Home, ".claude/skills"))
			s.symlink(filepath.Join(s.Home, ".claude/skills"), filepath.Join(s.Home, ".kiro/skills"))
		}},
		{name: "coverage shared through link and dot-dot", args: line("coverage --json"), unixOnly: true, fixture: func(s *sandbox) {
			s.mkdir(filepath.Join(s.Home, ".claude/inner"))
			s.symlink(filepath.Join(s.Home, ".claude/inner"), filepath.Join(s.Root, "link"))
			s.Vars["GROK_HOME"] = s.Root + "/link/.."
		}},
		{name: "coverage trailing separator in HOME", args: line("coverage"), unixOnly: true,
			fixture: func(s *sandbox) { s.Vars["HOME"] = s.Home + "//" }},
		{name: "coverage wide HOME", args: line("coverage"), unixOnly: true,
			fixture: homeNamed("中文目錄 Ａｱ á e\u00adf x\u200by ☰ a\tb")},
		{name: "coverage emoji HOME", args: line("coverage"), unixOnly: true, fixture: func(s *sandbox) {
			// One glyph per line, so each width is pinned on its own.
			s.Vars["HOME"] = s.Root + "/q\n" + strings.Join([]string{
				"👨\u200d👩\u200d👧", "🏳\ufe0f\u200d🌈", "🏳\u200d🌈", "❤\ufe0f\u200d🔥", "👨\u200dx", "中\u200d中",
				"❤", "❤\ufe0f", "a\ufe0f", "#\ufe0f\u20e3", "⌚\ufe0e", "👍🏽", "☝🏽", "x🏽", "🇹🇼🇯", "👩🏽\u200d💻",
				"©\ufe0f", "\U0001F6D8", "\u17d8", "क्ष",
			}, "|\n") + "|\n/z"
		}},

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

// homeNamed uses a HOME with an unusual name; it need not exist.
func homeNamed(name string) func(*sandbox) {
	return func(s *sandbox) { s.Vars["HOME"] = filepath.Join(s.Root, name) }
}
