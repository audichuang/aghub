package parity

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func skillText(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\nauthor: me\nlicense: MIT\n---\n\n# " + name + "\n\nBody of " + name + ".\n"
}

// launcherStubs puts desktop launchers on PATH that record their arguments.
func launcherStubs(exit string, names ...string) func(*sandbox) {
	return func(s *sandbox) {
		for _, name := range names {
			path := filepath.Join(s.Root, "bin", name)
			s.write(path, "#!/bin/sh\nexit "+exit+"\n")
			if err := os.Chmod(path, 0o755); err != nil {
				s.t.Fatal(err)
			}
		}
	}
}

func skillCases() []apiCase {
	plain := seededFiles(map[string]string{
		".claude/skills/alpha/SKILL.md":      skillText("alpha", "first"),
		".claude/skills/alpha/notes.txt":     "n",
		".claude/skills/alpha/Sub/b.txt":     "b",
		".claude/skills/alpha/Sub/a.txt":     "a",
		".claude/skills/group/beta/SKILL.md": skillText("beta", "nested"),
		".agents/skills/shared/SKILL.md":     skillText("shared", "shared slot"),
		".aghub/stored/SKILL.md":             skillText("stored", "nobody reads it"),
		".claude/skills/broken/SKILL.md":     "no frontmatter\n",
		".cursor/skills/alpha/SKILL.md":      skillText("alpha", "cursor's own"),
		"@.claude/skills/local/SKILL.md":     skillText("local", "project one"),
		"@.agents/skills/both/SKILL.md":      skillText("both", "project shared"),
		"outside/SKILL.md":                   skillText("outside", "not in a root"),
		"source/My Skill/SKILL.md":           skillText("My Skill", "to import"),
		"source/My Skill/scripts/run.sh":     "echo\n",
		"source/plain/readme.md":             "x",
		".claude.json":                       `{"skillUsage":{"alpha":{"usageCount":3,"lastUsedAt":1700000000000},"gone":{"usageCount":1}}}`,
		".agents/.skill-lock.json":           `{"version":3,"skills":{"shared":{"source":"o/r","sourceType":"github","sourceUrl":"https://user:tok@github.com/o/r.git","skillPath":"skills/shared/SKILL.md","skillFolderHash":"abc","installedAt":"2025-01-01T00:00:00Z","updatedAt":"2025-01-02T00:00:00Z","own":1},"ghost":{"source":"o/r","sourceType":"github","sourceUrl":"https://github.com/o/r.git","skillFolderHash":"","contentHash":"ff","installedAt":"a","updatedAt":"b","pluginName":"p"}},"lastSelectedAgents":["claude"]}`,
		"@skills-lock.json":                  `{"version":1,"skills":{"local":{"source":"o/r","sourceType":"github","computedHash":"aa"},"missing":{"source":"o/r","sourceType":"github","computedHash":"bb"}}}`,
	})
	const project = "?scope=project&project_root={PROJ}"
	created := `{"name":"New Skill","description":"d\nmore","author":"a","version":"1","content":"# Body\n","tools":["Read","Bash"]}`
	inBoth := `"scope":"project","project_root":"{PROJ}"`

	return []apiCase{
		{name: "skills read", seed: plain, calls: []apiCall{
			get("/agents/claude/skills"), get("/agents/claude/skills" + project), get("/agents/claude/skills?scope=all"),
			get("/agents/claude/skills?scope=all&project_root={PROJ}"), get("/agents/codex/skills"),
			get("/agents/all/skills"), get("/agents/all/skills?scope=all&project_root={PROJ}&include_managed=true"),
			get("/agents/all/skills" + project),
			get("/agents/claude/skills/alpha"), get("/agents/claude/skills/nope"), get("/agents/claude/skills/local?scope=all&project_root={PROJ}"),
			get("/agents/claude/skills/nope?scope=all"),
			get("/skills/usage"), get("/skills/withheld"), get("/skills/withheld" + project), get("/skills/withheld?scope=all"),
			get("/skills/health"), get("/skills/health?scope=all&project_root={PROJ}"), get("/skills/health?agents=all"),
			get("/skills/health?agents=claude,cursor&scope=project&project_root={PROJ}"), get("/skills/health?agents=nobody"),
			get("/skills/health?agents=all,claude"),
			get("/skills/alpha/holders"), get("/skills/shared/holders"), get("/skills/nope/holders"), get("/skills/local/holders" + project),
			get("/skills/alpha/holders?scope=all"),
			get("/skills/lock/global"), get("/skills/lock/project?project_path={PROJ}"), get("/skills/lock/project"),
			get("/skills/lock/project?project_path={HOME}/nowhere"),
		}},
		{name: "skill content and tree", seed: plain, calls: []apiCall{
			get("/skills/content?path={HOME}/.claude/skills/alpha/SKILL.md"), get("/skills/content?path=~/.claude/skills/alpha/SKILL.md"),
			get("/skills/content?path={HOME}/.claude/skills/alpha/notes.txt"), get("/skills/content?path={HOME}/.claude/skills/broken/SKILL.md"),
			get("/skills/content?path={HOME}/.claude/skills/nope/SKILL.md"), get("/skills/content?path={HOME}/outside/SKILL.md"),
			get("/skills/content?path={HOME}/.claude/skills/alpha/../../../outside/SKILL.md"), get("/skills/content"),
			get("/skills/content?path=&scope=global"), get("/skills/content?path=x&scope=bad"),
			get("/skills/content?path={PROJ}/.claude/skills/local/SKILL.md"),
			get("/skills/content?path={PROJ}/.claude/skills/local/SKILL.md&scope=project&project_root={PROJ}"),
			get("/skills/tree?path={HOME}/.claude/skills/alpha/SKILL.md"), get("/skills/tree?path=~/.claude/skills/alpha"),
			get("/skills/tree?path={HOME}/.claude/skills/nope"), get("/skills/tree?path={HOME}/outside"), get("/skills/tree"),
			get("/skills/tree?path={PROJ}/.claude/skills/local&scope=all&project_root={PROJ}"),
		}},
		{name: "skill life", seed: plain, calls: []apiCall{
			send("POST /agents/claude/skills", created),
			// The desktop creates once per picked agent.
			send("POST /agents/cursor/skills", created),
			send("POST /agents/codex/skills", created),
			send("POST /agents/claude/skills", created),
			get("/agents/claude/skills/New%20Skill"),
			send("POST /agents/claude/skills"+project, `{"name":"proj-made","tools":[]}`),
			send("POST /agents/claude/skills", `{"name":"alpha"}`),
			send("PUT /agents/claude/skills/New%20Skill", `{"description":"changed","tools":[" Write ",""],"enabled":false}`),
			send("PUT /agents/claude/skills/New%20Skill", `{"content":"new body\n","author":"b","version":"2"}`),
			send("PUT /agents/claude/skills/New%20Skill", `{"name":"Renamed One"}`),
			get("/agents/cursor/skills"),
			send("PUT /agents/claude/skills/Renamed%20One", `{"name":"alpha"}`),
			send("PUT /agents/claude/skills/alpha", `{"name":"alpha-two"}`),
			send("PUT /agents/claude/skills"+project+"", "{}"),
			send("PUT /agents/claude/skills/nope", "{}"),
			send("POST /agents/claude/skills/Renamed%20One/disable", ""),
			send("POST /agents/claude/skills/nope/enable", ""),
			send("DELETE /agents/claude/skills/Renamed%20One", ""),
			send("DELETE /agents/claude/skills/Renamed%20One?confirm=true", ""),
			send("DELETE /agents/cursor/skills/Renamed%20One?confirm=true&agents=cursor,codex,claude", ""),
			send("DELETE /agents/cursor/skills/Renamed%20One?confirm=true", ""),
			send("DELETE /agents/claude/skills/beta?confirm=true", ""),
			send("DELETE /agents/claude/skills/shared?all_agents=true", ""),
			send("DELETE /agents/claude/skills/shared?all_agents=true&confirm=true", ""),
			send("DELETE /agents/claude/skills/proj-made?confirm=true&scope=project&project_root={PROJ}", ""),
			send("DELETE /agents/claude/skills/alpha?confirm=true&agents=nobody", ""),
		}},
		{name: "skill refusals", seed: plain, calls: append(bodies("POST /agents/claude/skills",
			"", "{", "null", "{}", `{"name":1}`, `{"name":"a","tools":"x"}`, `{"name":"a","tools":[1]}`, `{"name":"a","description":2}`),
			send("POST /agents/claude/skills?scope=all", `{"name":"a"}`),
			send("POST /agents/claude/skills?scope=project", `{"name":"a"}`),
			send("POST /agents/pi/skills?scope=bad", `{"name":"a"}`),
			get("/agents/nobody/skills"), get("/agents/jetbrains-ai/skills"), get("/agents/jetbrains-ai/skills?scope=all"),
			send("POST /agents/jetbrains-ai/skills", `{"name":"a"}`),
			send("POST /agents/claude/skills/import", `{}`),
			send("POST /agents/claude/skills/import?scope=all", `{"path":"x"}`),
			send("POST /agents/claude/skills/import", `{"path":"{HOME}/nowhere"}`),
			send("POST /agents/claude/skills/import", `{"path":"{HOME}/source/plain"}`),
			send("PUT /agents/claude/skills/alpha", `{"enabled":"x"}`),
			send("PUT /agents/claude/skills/alpha?scope=all", `{}`),
			send("DELETE /agents/claude/skills/alpha?scope=all", ""),
			send("POST /skills/transfer", `{}`),
			send("POST /skills/reconcile", `{"source":{"agent":"claude","scope":"global","name":"alpha"},"removed":["claude"]}`),
			send("DELETE /skills/by-path", `{}`),
			send("DELETE /skills/by-path", `{"source_path":"x","agents":[],"scope":"global"}`),
			send("DELETE /skills/by-path", `{"source_path":"x","agents":["claude,cursor"],"scope":"global"}`),
			send("DELETE /skills/by-path", `{"source_path":"x","agents":["claude"],"scope":"all"}`),
			send("DELETE /skills/by-name", `{"name":"alpha","scopes":[]}`),
			send("DELETE /skills/by-name", `{"name":"alpha","scopes":[{"scope":"global","agents":[]}]}`),
			send("POST /skills/prune-lock", `{"scope":"all"}`),
			send("POST /skills/prune-lock", `{"scope":"project"}`),
			send("POST /skills/repair", `{"scope":"all"}`),
			send("POST /skills/repair", `{"scope":"global","dry_run":1}`),
			send("POST /skills/repair", `{"scope":"global"}`, "Content-Type: text/plain"),
			send("POST /skills/open", `{}`),
			send("POST /skills/open", `{"skill_path":"x","editor":"emacs"}`),
			send("POST /skills/edit", `{}`),
		)},
		{name: "skill import", seed: plain, calls: []apiCall{
			send("POST /agents/claude/skills/import", `{"path":"{HOME}/source/My Skill"}`),
			send("POST /agents/cursor/skills/import", `{"path":"{HOME}/source/My Skill"}`),
			send("POST /agents/claude/skills/import", `{"path":"{HOME}/source/My Skill","name":"Other"}`),
			send("POST /agents/claude/skills/import"+project, `{"path":"{HOME}/source/My Skill/SKILL.md"}`),
			send("POST /agents/claude/skills/import", `{"path":"{HOME}/.claude/skills/alpha","name":null}`),
		}},
		{name: "skill removal by path and name", seed: plain, calls: []apiCall{
			send("POST /agents/claude/skills", `{"name":"made"}`), send("POST /agents/cursor/skills", `{"name":"made"}`),
			send("POST /agents/claude/skills"+project, `{"name":"made"}`),
			send("DELETE /skills/by-path", `{"source_path":"{HOME}/.claude/skills/made","agents":["claude"],"scope":"global"}`),
			send("DELETE /skills/by-path", `{"source_path":"{HOME}/.claude/skills/group","agents":["claude"],"scope":"global","confirm":true}`),
			send("DELETE /skills/by-path", `{"source_path":"{HOME}/outside","agents":["claude"],"scope":"global","confirm":true}`),
			send("DELETE /skills/by-path", `{"source_path":"~/.claude/skills/alpha/SKILL.md","agents":["claude"],"scope":"global","confirm":true}`),
			send("DELETE /skills/by-path", `{"source_path":"{HOME}/.claude/skills/nope","agents":["claude"],"scope":"global","confirm":true}`),
			send("DELETE /skills/by-path", `{"source_path":"{HOME}/.agents/skills/shared","agents":["codex"],"scope":"global","confirm":true}`),
			send("DELETE /skills/by-name", `{"name":"made","scopes":[{"scope":"global","agents":["claude","cursor"]},{`+inBoth+`,"agents":["claude"]}]}`),
			send("DELETE /skills/by-name", `{"name":"made","scopes":[{"scope":"global","agents":["claude"]},{`+inBoth+`,"agents":["claude"]}]}`),
			send("DELETE /skills/by-name", `{"name":"shared","confirm":true,"scopes":[{"scope":"global","agents":["codex"]}]}`),
			send("DELETE /skills/by-name", `{"name":"made","confirm":true,"scopes":[{"scope":"global","agents":["claude","cursor"]},{`+inBoth+`,"agents":["claude"]}]}`),
			send("DELETE /skills/by-name", `{"name":"made","confirm":true,"scopes":[{"scope":"global","agents":["claude"]}]}`),
		}},
		{name: "skill prune and repair", seed: plain, calls: []apiCall{
			send("POST /skills/prune-lock", `{"scope":"global"}`),
			send("POST /skills/prune-lock", `{"scope":"project","projectRoot":"{PROJ}"}`),
			send("POST /skills/repair", `{"scope":"global"}`),
			send("POST /skills/repair", `{"scope":"global","name":"shared","dry_run":false}`),
			send("POST /skills/repair", `{"scope":"global","name":"nope","dry_run":false}`),
			send("POST /skills/repair", `{"scope":"project","project_root":"{PROJ}","dry_run":false}`),
			send("POST /skills/repair", `{"scope":"global","dry_run":false}`),
			send("POST /skills/prune-lock", `{"scope":"global","confirm":true}`),
			send("POST /skills/prune-lock", `{"scope":"project","projectRoot":"{PROJ}","confirm":true}`),
			get("/skills/lock/global"),
		}},
		{name: "skill transfer and reconcile", seed: plain, calls: []apiCall{
			send("POST /agents/claude/skills", `{"name":"made","content":"x\n"}`),
			send("POST /skills/transfer", `{"source":{"agent":"claude","scope":"global","name":"made"},"destinations":[{"agent":"cursor","scope":"global"},{"agent":"claude",`+inBoth+`}]}`),
			send("POST /skills/transfer", `{"source":{"agent":"claude","scope":"global","name":"nope"},"destinations":[{"agent":"cursor","scope":"global"}]}`),
			send("POST /skills/transfer", `{"source":{"agent":"claude","scope":"global","name":"made"},"destinations":[]}`),
			send("POST /skills/reconcile", `{"source":{"agent":"claude","scope":"global","name":"made"},"added":["codex"],"removed":["cursor"],"confirm":true}`),
			send("POST /skills/reconcile", `{"source":{"agent":"claude","scope":"global","name":"made"},"added":["cursor"],"removed":["claude"]}`),
			send("POST /skills/reconcile", `{"source":{"agent":"claude","scope":"global","name":"made"},"added":["cursor"],"removed":["claude"],"confirm":true}`),
			send("POST /skills/reconcile", `{"source":{"agent":"claude","scope":"global","name":"made"},"removed":["cursor","codex"],"confirm":true}`),
			send("POST /skills/reconcile", `{"source":{"agent":"cursor","scope":"global","name":"alpha"},"added":["claude"],"removed":["cursor"],"confirm":true}`),
		}},
		// A Master a shared folder serves stays, and the refusal says who reads it.
		{name: "skill reconcile refused over a shared folder", seed: plain, calls: []apiCall{
			send("POST /skills/reconcile", `{"source":{"agent":"codex","scope":"global","name":"shared"},"removed":["codex"],"confirm":true}`),
			send("POST /skills/reconcile", `{"source":{"agent":"codex","scope":"global","name":"shared"},"added":["claude"],"removed":["codex"],"confirm":true}`),
			send("POST /skills/reconcile", `{"source":{"agent":"codex","scope":"global","name":"shared"},"added":["claude"],"removed":["codex","cursor"]}`),
			send("POST /skills/reconcile", `{"source":{"agent":"codex",`+inBoth+`,"name":"both"},"removed":["codex"],"confirm":true}`),
		}},
		// A relink that cannot finish puts the folder and every link back.
		{name: "skill rename rolled back", seed: func(s *sandbox) {
			s.write(filepath.Join(s.Home, ".cursor/skills/taken/SKILL.md"), skillText("someone-else", "in the way"))
		}, calls: []apiCall{
			send("POST /agents/claude/skills", `{"name":"made"}`), send("POST /agents/cursor/skills", `{"name":"made"}`),
			send("PUT /agents/claude/skills/made", `{"name":"taken"}`),
			get("/agents/claude/skills"), get("/agents/cursor/skills"),
		}},
		{name: "skill folder handed to a launcher", linuxOnly: true, seed: launcherStubs("0", "xdg-open"), calls: []apiCall{
			send("POST /skills/open", `{"skill_path":"{HOME}/.claude/skills/a/SKILL.md"}`),
		}},
		{name: "skill folder launchers that fail", linuxOnly: true, seed: launcherStubs("3", "xdg-open", "kde-open"), calls: []apiCall{
			send("POST /skills/open", `{"skill_path":"{HOME}/a/SKILL.md","editor":"zed"}`),
		}},
		{name: "skill folder that is not there", linuxOnly: true, calls: []apiCall{
			send("POST /skills/open", `{"skill_path":"{HOME}/a/SKILL.md"}`),
		}},
		{name: "skill folder in an editor", unixOnly: true, seed: fakeEditor("zed"), calls: []apiCall{
			send("POST /skills/edit", `{"skill_path":"{HOME}/a/SKILL.md"}`),
		}},
	}
}

func TestAPISkills(t *testing.T) {
	for _, c := range skillCases() {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			if c.unixOnly && runtime.GOOS == "windows" {
				t.Skip("unix only")
			}
			if c.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("linux only")
			}
			runAPICase(t, c)
		})
	}
}
