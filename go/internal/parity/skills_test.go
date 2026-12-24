package parity

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// dirLink is how this OS links a skill dir without privileges.
func dirLink(s *sandbox, target, link string) {
	if runtime.GOOS == "windows" {
		s.junction(target, link)
	} else {
		s.symlink(target, link)
	}
}

func skillAt(s *sandbox, dir, name string, extra ...string) string {
	front := "---\nname: " + name + "\ndescription: about " + name + "\n"
	for _, line := range extra {
		front += line + "\n"
	}
	s.write(filepath.Join(dir, "SKILL.md"), front+"---\nbody\n")
	return dir
}

func globalLock(s *sandbox, content string) {
	s.write(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"), content)
}

// lockEntries writes a v3 global lock of name, source, sourceType triples.
func lockEntries(s *sandbox, triples ...string) {
	body := ""
	for i := 0; i < len(triples); i += 3 {
		if i > 0 {
			body += ","
		}
		body += fmt.Sprintf(`%q:{"source":%q,"sourceType":%q,"sourceUrl":"u","skillPath":"skills/a/SKILL.md",`+
			`"skillFolderHash":"","installedAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"}`,
			triples[i], triples[i+1], triples[i+2])
	}
	globalLock(s, `{"version":3,"skills":{`+body+`}}`)
}

// skillWorld holds one of everything the readers tell apart, in both scopes.
func skillWorld(s *sandbox) {
	at := func(parts ...string) string { return filepath.Join(append([]string{s.Home}, parts...)...) }
	store := func(name string) string { return at(".aghub", name) }
	claude := func(name string) string { return at(".claude", "skills", name) }

	skillAt(s, store("alpha"), "alpha", "author: me", `version: "1.2"`, "allowed-tools: Read, Bash")
	skillAt(s, store("pdf-tools"), "PDF Tools", "metadata:", "  note: a description long enough to be cut off in the table, past sixty characters")
	skillAt(s, store("stray"), "stray")
	skillAt(s, store("chained"), "chained")
	skillAt(s, store("bad"), "nope")
	skillAt(s, store("foreign"), "foreign")
	skillAt(s, store("conflict"), "conflict")
	skillAt(s, store(filepath.Join(".quarantine", "old")), "old")
	linked := skillAt(s, filepath.Join(s.Root, "elsewhere", "linked-master"), "linked-master")
	dirLink(s, linked, store("linked-master"))

	dirLink(s, store("alpha"), claude("alpha"))
	dirLink(s, store("pdf-tools"), at(".agents", "skills", "pdf-tools"))
	dirLink(s, at(".agents", "skills", "pdf-tools"), claude("pdf-tools"))
	dirLink(s, store("chained"), at(".agents", "skills", "chained"))
	dirLink(s, at(".agents", "skills", "chained"), claude("chained"))
	dirLink(s, filepath.Join(s.Root, "nowhere"), claude("dead"))
	dirLink(s, store("linked-master"), claude("linked-master"))
	dirLink(s, skillAt(s, filepath.Join(s.Root, "elsewhere", "foreign"), "foreign"), claude("foreign"))
	s.write(claude("conflict"), "a file")
	dirLink(s, store("alpha"), at(".cursor", "skills", "stray"))

	skillAt(s, claude(filepath.Join("group", "nested")), "nested")
	s.write(claude(filepath.Join("lower", "skill.md")), "---\nname: lower\ndescription: d\n---\n")
	s.write(claude(filepath.Join("broken", "SKILL.md")), "no frontmatter")
	s.write(claude(filepath.Join("latin", "SKILL.md")), "---\nname: \xff\n---\n")
	skillAt(s, claude(filepath.Join("latin", "sub")), "sub")
	s.mkdir(claude(filepath.Join("dirmd", "SKILL.md")))
	skillAt(s, claude(filepath.Join("dirmd", "inner")), "inner")
	skillAt(s, at(".cursor", "skills", "forked"), "alpha")

	skillAt(s, filepath.Join(s.Project, ".claude", "skills", "proj-only"), "proj-only")
	skillAt(s, filepath.Join(s.Project, ".claude", "skills", "alpha"), "alpha")
	skillAt(s, filepath.Join(s.Project, ".aghub", "pskill"), "pskill")
	s.write(filepath.Join(s.Project, "skills-lock.json"), `{"version":1,"skills":{`+
		`"pskill":{"source":"o/r","sourceType":"github","computedHash":"x"},`+
		`"gone":{"source":"o/r","sourceType":"github","computedHash":"x"}}}`)

	lockEntries(s, "alpha", "o/r", "github", "PDF Tools", "o/r", "Git", "ghost", "/tmp/x", "local",
		"chained", "u", "GitLab", "bad", "", "github")
	s.write(at(".claude.json"), `{"skillUsage":{"alpha":{"usageCount":3,"lastUsedAt":1700000000000},`+
		`"nested":{"usageCount":1},"PDF Tools":[2,null],"chained":{"usageCount":-1}}}`)
	s.Dir = s.Project
}

// only is a world holding a single kind of fault.
func only(fault string) func(*sandbox) {
	return func(s *sandbox) {
		master := filepath.Join(s.Home, ".aghub", "one")
		claude := filepath.Join(s.Home, ".claude", "skills", "one")
		switch fault {
		case "chain":
			skillAt(s, master, "one")
			shared := filepath.Join(s.Home, ".agents", "skills", "one")
			dirLink(s, master, shared)
			dirLink(s, shared, claude)
		case "linked master":
			dirLink(s, skillAt(s, filepath.Join(s.Root, "elsewhere"), "one"), master)
			dirLink(s, master, claude)
		case "orphan master":
			skillAt(s, master, "one")
		}
		s.Dir = s.Project
	}
}

// chmod restricts a path under the home, to take read access away.
func chmod(build func(*sandbox), mode os.FileMode, rel ...string) func(*sandbox) {
	return func(s *sandbox) {
		build(s)
		path := filepath.Join(append([]string{s.Home}, rel...)...)
		info, err := os.Stat(path)
		if err != nil {
			s.t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			s.t.Fatal(err)
		}
		s.t.Cleanup(func() { os.Chmod(path, info.Mode().Perm()) })
	}
}

func TestSkillCases(t *testing.T) {
	var cases []parityCase
	add := func(prefix string, fixture func(*sandbox), commands ...string) {
		for _, command := range commands {
			cases = append(cases, parityCase{name: prefix + " " + command, args: line(command), fixture: fixture})
		}
	}
	add("world", skillWorld,
		"get skills", "-g get skills", "-p get skills --json", "--all get skills --json -v", "-g get skills -v",
		"-a all get skills", "-a ALL --all get skills --json -v", "-a all -g get skills --json -v", "-a all -p get skills --json",
		"-a claude,cursor get skills --json -v", "-a cursor -g get skills", "-a all,claude get skills",
		"-g describe skills alpha", "-g describe skills alpha --json -v", "describe skills alpha",
		"--all describe skills proj-only --json", "-g describe skills PDF --json", "describe skills ghost --json",
		"-g describe skills nested -v",
		"doctor", "doctor --json --fail-on-issues", "doctor --fail-on-issues -v", "-g doctor --verify-links --fail-on-issues",
		"-p doctor --verify-links", "--all doctor --verify-links --json",
		"-a all doctor --verify-links --json --fail-on-issues", "-a all doctor --verify-links",
		"-a claude,cursor,gemini doctor --verify-links --fail-on-issues",
		"skill-usage", "skill-usage --json", "skill-usage -g -v", "skill-usage -p", "skill-usage --all --json",
	)
	for _, fault := range []string{"chain", "linked master", "orphan master"} {
		add(fault, only(fault), "-g doctor --verify-links --fail-on-issues", "-g doctor --verify-links --json --fail-on-issues",
			"-g doctor --fail-on-issues")
	}
	empty := func(s *sandbox) { s.Dir = s.Project }
	add("empty", empty, "get skills", "get skills --json", "doctor", "doctor --json", "-a all doctor --verify-links --fail-on-issues",
		"skill-usage", "skill-usage --json", "describe skills x")
	add("unsanitized name", func(s *sandbox) {
		master := skillAt(s, filepath.Join(s.Home, ".aghub", "pdf-tools"), "PDF Tools")
		dirLink(s, master, filepath.Join(s.Home, ".claude", "skills", "pdf-tools"))
		lockEntries(s, "PDF Tools", "o/r", "github")
	}, "-g doctor --verify-links --fail-on-issues", "-g doctor --verify-links --json")

	for name, content := range map[string]string{"conflicted": "<<<<<<< HEAD\n", "truncated": `{"version":3,"skills":{`,
		"not json": "not json"} {
		add(name+" lock", func(s *sandbox) { globalLock(s, content) }, "-g doctor", "-g doctor --json")
	}
	// The warning quotes serde_json's account of a document of the wrong shape.
	entry := `"source":"o","sourceType":"git","sourceUrl":"u","skillFolderHash":"","installedAt":"i","updatedAt":"u","computedHash":"h"`
	for i, content := range []string{
		`{}`, `{"version":3}`, `{"skills":{}}`, "[]", "3", "-1.5", `"x\ty"`, "null", "true", "tru",
		`{"version":3,"skills":[]}`, `{"version":3,"skills":{"a":3}}`, `{"version":3,"skills":{"a":{}}}`,
		`{"version":3,"skills":{"a":{"source":"o"}}}`, `{"version":"3","skills":{}}`, `{"version":-1,"skills":{}}`,
		`{"version":4294967296,"skills":{}}`, `{"version":1.5,"skills":{}}`, `{"version":3,"version":3,"skills":{}}`,
		`{"version":3,"skills":{"a":{` + entry + `,"source":"p"}}}`, `{"version":3,"skills":{"a":{` + entry + `,"ref":1}}}`,
		`{"version":3,"skills":{},"dismissed":[]}`, `{"version":3,"skills":{},"dismissed":{"findSkillsPrompt":1}}`,
		`{"version":3,"skills":{},"lastSelectedAgents":["a",2]}`, `{"version":3,"skills":{},"lastSelectedAgents":{}}`,
		`{"version":3,"skills":{},"x":"\ud800"}`, `{"version":3,"skills":{},"x":1e999}`, `{"version":3,"skills":{},}`,
		"{\n  \"version\": 3,\n  \"skills\": {\n    \"a\": {}\n  }\n}\n", `{"version":3,"skills":{}} x`,
		`{"version":3,"skills":{},"x":` + strings.Repeat("[", 200) + strings.Repeat("]", 200) + "}",
	} {
		add(fmt.Sprintf("shape %d global lock", i), func(s *sandbox) { globalLock(s, content) }, "-g doctor --json")
		add(fmt.Sprintf("shape %d project lock", i), func(s *sandbox) {
			s.write(filepath.Join(s.Project, "skills-lock.json"), content)
			s.Dir = s.Project
		}, "-p doctor")
	}
	add("directory lock", func(s *sandbox) {
		s.mkdir(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"))
	}, "-g doctor --json")
	add("broken project lock", func(s *sandbox) {
		s.write(filepath.Join(s.Project, "skills-lock.json"), "nope")
		s.Dir = s.Project
	}, "-p doctor", "doctor --json")

	// Loading an agent's skills also reads its MCP config and sub-agents.
	claudeConfig := func(content string) func(*sandbox) {
		return func(s *sandbox) {
			dirLink(s, skillAt(s, filepath.Join(s.Home, ".aghub", "alpha"), "alpha"),
				filepath.Join(s.Home, ".claude", "skills", "alpha"))
			s.write(filepath.Join(s.Home, ".claude.json"), content)
			s.Dir = s.Project
		}
	}
	for name, content := range map[string]string{
		"mcp not an object": `{"mcpServers":3}`, "mcp not json": "{oops",
		"one mcp": `{"mcpServers":{"a":{"command":"x"}}}`,
	} {
		add(name, claudeConfig(content), "get skills -v", "-g describe skills alpha --json -v", "get skills --json",
			"-a all get skills --json", "-a claude,codex get skills -v", "skill-usage", "skill-usage --json -v")
	}
	// Every dialect words its own broken file.
	brokenConfig := func(agent, path string, docs []string, commands ...string) {
		for i, doc := range docs {
			fixture := func(s *sandbox) {
				s.write(filepath.Join(append([]string{s.Home}, strings.Split(path, "/")...)...), doc)
				s.Dir = s.Project
			}
			for _, command := range commands {
				add(fmt.Sprintf("%s config %d", agent, i), fixture, strings.ReplaceAll(command, "AGENT", agent))
			}
		}
	}
	readers := []string{"-a AGENT get skills", "-a AGENT get skills --json", "-a all get skills --json -v",
		"-a AGENT describe skills one --json"}
	tomlDocs := []string{"{oops", "a = ", "[x"}
	brokenConfig("codex", ".codex/config.toml", tomlDocs, readers...)
	brokenConfig("grok", ".grok/config.toml", tomlDocs, readers...)
	brokenConfig("mistral", ".vibe/config.toml", tomlDocs, readers...)
	jsonDocs := []string{"[", "{oops"}
	brokenConfig("openclaw", ".openclaw/openclaw.json", jsonDocs, readers...)
	brokenConfig("cursor", ".cursor/mcp.json", jsonDocs, readers...)
	brokenConfig("gemini", ".gemini/settings.json", jsonDocs, readers...)
	brokenConfig("opencode", ".config/opencode/opencode.json", jsonDocs, readers...)
	brokenConfig("hermes", ".hermes/config.yaml", []string{"a: {b", "\ta: 1"}, readers...)
	// A wrong type is reported before a syntax error further on.
	brokenConfig("opencode", ".config/opencode/opencode.json", []string{
		"5", "-0", "1e20", "1e400", `"\u0001é"`, "[}", `{"mcp":[`, `{"mcp":null}`, `{"mcp":5,"mcp":{}}`, `{"mcp":{},"mcp":{}}`,
		`{"$schema":`, `{"$schema":{`, `{"x":`, `{"mcp":{"a":{"type":`, `{"mcp":{"a":{"enabled":`, `{"mcp":{"a":{"timeout":-1`,
		`{"mcp":{"a":{"timeout":1.50 oops`, "{\"mcp\":{\"a\":{\"env\":{},\n\"environment\" oops", `{"mcp":{"a":{"command":["x",1`,
		`{"mcp":{"a":{"command":["x"`, `{"mcp":{"a":{"headers":{"K":null`, `{"mcp":{"a":5,"a":{"url":"u"}}}`,
	}, "-a opencode get skills --json")
	// serde_yaml meets a bad value before a later syntax error, too.
	brokenConfig("hermes", ".hermes/config.yaml", []string{
		"a: 1\na: 2\nb: {c", "a: !!int x\nb: [", "a: 1\n--- x\n", "a: 1\na: 2\n---\nb", "\"a:\n  b\"\nc", "{: h\n  a: [1, true]\nb: {",
		"a: {K-0\n  r:\n", "a: [1, [2]\nb: 1", "a: *b", "a: !%FF 5", "- ! x\n- !y%20z {a: 1}\n",
	}, "-a hermes get skills --json")
	add("one sub-agent", func(s *sandbox) {
		claudeConfig("{}")(s)
		s.write(filepath.Join(s.Home, ".claude", "agents", "x.md"), "---\nname: x\ndescription: d\n---\n")
	}, "get skills -v", "-a all get skills --json -v")
	for _, mode := range []os.FileMode{0, 0o100} {
		for _, command := range []string{"get skills", "get skills --json", "-a all get skills --json", "skill-usage -v"} {
			cases = append(cases, parityCase{name: fmt.Sprintf("claude.json mode %o %s", mode, command), args: line(command),
				fixture: chmod(claudeConfig("{}"), mode, ".claude.json"), unixOnly: true})
		}
	}
	for _, command := range []string{"-g get skills", "-g get skills --json", "-g describe skills alpha", "-a all -g get skills --json",
		"skill-usage -v"} {
		cases = append(cases, parityCase{name: "unreadable sub-agent dir " + command, args: line(command),
			fixture: chmod(func(s *sandbox) {
				claudeConfig("{}")(s)
				s.mkdir(filepath.Join(s.Home, ".claude", "agents"))
			}, 0, ".claude", "agents"), unixOnly: true})
	}

	// Mode bits cannot take read access away on Windows.
	denied := []struct {
		name string
		rel  []string
	}{
		{"skills dir", []string{".claude", "skills"}},
		{"group dir", []string{".claude", "skills", "group"}},
		{"manifest", []string{".aghub", "alpha", "SKILL.md"}},
		{"master store", []string{".aghub"}},
	}
	for _, d := range denied {
		for _, command := range []string{"-g get skills", "-g get skills --json", "-a all -g get skills --json",
			"-g describe skills alpha --json", "-g doctor --verify-links --json", "skill-usage -v"} {
			cases = append(cases, parityCase{name: "unreadable " + d.name + " " + command, args: line(command),
				fixture: chmod(skillWorld, 0, d.rel...), unixOnly: true})
		}
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, c) })
	}
}
