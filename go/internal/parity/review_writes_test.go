package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// Losses that the final review found in both builds, or only in this one.

// seededAgents are sub-agents nobody names in the commands below, each of a kind
// that a rewrite would change.
var seededAgents = map[string]string{
	".claude/agents/old.md":        "---\nname: old\n---\nold\n",
	".claude/agents/win.md":        "---\r\nname: win\r\ndescription: windows one\r\ntools: Read\r\n---\r\nbody\r\n",
	".claude/agents/bom.md":        "\uFEFF---\nname: bom\ndescription: d\ntools: Read\n---\nbody\n",
	".claude/agents/colon.md":      "---\nname: colon\ndescription: Use when: something\ntools: Read\n---\nbody\n",
	".claude/agents/comment.md":    "---\nname: comment\n# mine\ndescription: 'd'\n---\nbody\n",
	".claude/agents/filex.md":      "---\nname: other-name\ndescription: d\n---\nbody\n",
	".codex/agents/old.toml":       "name = \"old\"\ndeveloper_instructions = \"b\"\n",
	".codex/agents/keep.toml":      "# mine\nname = \"keep\"\nmodel = \"m\" # why\ndeveloper_instructions = \"b\"\n",
	".codex/agents/filex.toml":     "name = \"other\"\nmodel = \"m\"\ndeveloper_instructions = \"b\"\n",
	".copilot/agents/a+b.agent.md": "---\ndescription: d\n---\nbody\n",
}

// changedAgents runs args and lists the sub-agent files whose bytes or times it
// changed, "-" before a removed one and "+" before a new one.
func changedAgents(s *sandbox, run func()) string {
	files := func() map[string]string {
		out := map[string]string{}
		for _, dir := range []string{".claude/agents", ".codex/agents", ".copilot/agents"} {
			entries, _ := os.ReadDir(s.at("home/" + dir))
			for _, e := range entries {
				info, err := e.Info()
				if err != nil {
					s.t.Fatal(err)
				}
				out[dir+"/"+e.Name()] = info.ModTime().String() + s.text("home/"+dir+"/"+e.Name())
			}
		}
		return out
	}
	before := files()
	run()
	after := files()
	var out []string
	for name, was := range before {
		if now, ok := after[name]; !ok {
			out = append(out, "-"+name)
		} else if now != was {
			out = append(out, name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			out = append(out, "+"+name)
		}
	}
	return strings.Join(out, " ")
}

func agentHome(s *sandbox) {
	past := time.Now().Add(-time.Hour)
	for rel, content := range seededAgents {
		s.write(s.at("home/"+rel), content)
		if err := os.Chtimes(s.at("home/"+rel), past, past); err != nil {
			s.t.Fatal(err)
		}
	}
}

func TestEditingOneSubAgentLeavesTheOthers(t *testing.T) {
	for _, c := range []struct {
		args, changes string
		want          []string // in the changed file
	}{
		{"-a claude delete sub-agents old --yes", "-.claude/agents/old.md", nil},
		{"-a claude delete sub-agents comment --yes", "-.claude/agents/comment.md", nil},
		{"-a claude delete sub-agents colon --yes", "-.claude/agents/colon.md", nil},
		{"-a claude delete sub-agents other-name --yes", "-.claude/agents/filex.md", nil},
		{"-a codex delete sub-agents old --yes", "-.codex/agents/old.toml", nil},
		{"-a claude update sub-agents win -d new", ".claude/agents/win.md",
			[]string{"---\r\nname: win\r\ndescription: new\r\ntools: Read\r\n---\r\nbody\r\n"}},
		{"-a claude update sub-agents win --instruction a\\nb", ".claude/agents/win.md",
			[]string{"---\r\nname: win\r\ndescription: windows one\r\ntools: Read\r\n---\r\na\r\nb"}},
		{"-a claude update sub-agents bom -d new", ".claude/agents/bom.md",
			[]string{"\uFEFF---\nname: bom\ndescription: new\ntools: Read\n---\nbody\n"}},
		{"-a claude update sub-agents other-name -d new", ".claude/agents/filex.md", []string{"name: other-name\ndescription: new\n"}},
		{"-a codex update sub-agents other -d new", ".codex/agents/filex.toml", []string{"name = \"other\"", "\"new\""}},
		{"-a copilot update sub-agents a+b -d new", ".copilot/agents/a+b.agent.md", []string{"description: new\n"}},
	} {
		t.Run(c.args, func(t *testing.T) {
			fixedDefect(t, agentHome, func(s *sandbox, bin string) string {
				var r result
				args := line("-g " + c.args)
				for i := range args {
					args[i] = strings.ReplaceAll(args[i], "\\n", "\n")
				}
				if got := changedAgents(s, func() { r = s.exec(bin, args...) }); r.code != 0 || got != c.changes {
					return fmt.Sprintf("changed %q: %+v", got, r)
				}
				if len(c.want) > 0 {
					return missing(s.text("home/"+c.changes), c.want...)
				}
				return ""
			})
		})
	}
}

// A file whose frontmatter cannot be read is the user's to fix: writing it
// would make a body of its own settings.
func TestUnreadableSubAgentIsNotWrapped(t *testing.T) {
	for _, args := range []string{
		"-a claude update sub-agents colon -d new --json",
		"-a claude transfer sub-agent --from-agent claude --name colon --to opencode codex --json",
		"-a claude reconcile sub-agent --from-agent claude --name colon --add opencode --remove claude --yes --json",
	} {
		t.Run(args, func(t *testing.T) {
			fixedDefect(t, agentHome, func(s *sandbox, bin string) string {
				var r result
				got := changedAgents(s, func() { r = s.exec(bin, line("-g "+args)...) })
				if r.code != 1 || got != "" || !strings.Contains(r.stdout+r.stderr, "colon.md") || s.has("home/.config/opencode/agents/colon.md") {
					return fmt.Sprintf("changed %q: %+v", got, r)
				}
				return ""
			})
		})
	}
}

// Another file that cannot be written does not stand in the way of a delete.
func TestDeleteBesideAReadOnlySubAgent(t *testing.T) {
	seed := all(agentHome, func(s *sandbox) { readOnly(s.t, s.at("home/.claude/agents/comment.md")) })
	fixedDefect(t, seed, func(s *sandbox, bin string) string {
		var r result
		if got := changedAgents(s, func() { r = s.exec(bin, line("-g -a claude delete sub-agents old --yes")...) }); r.code != 0 || got != "-.claude/agents/old.md" {
			return fmt.Sprintf("changed %q: %+v", got, r)
		}
		return ""
	})
}

func TestAPIEditingOneSubAgentLeavesTheOthers(t *testing.T) {
	fixedAPIDefect(t, agentHome, func(s *sandbox, call func(apiCall) apiAnswer) string {
		for _, c := range []struct {
			call    apiCall
			status  int
			changes string
		}{
			{send("DELETE /agents/claude/sub-agents/old?confirm=true", ""), 200, "-.claude/agents/old.md"},
			{send("PUT /agents/claude/sub-agents/win", `{"description":"new","instruction":"body"}`), 200, ".claude/agents/win.md"},
			{send("PUT /agents/claude/sub-agents/other-name", `{"description":"new","instruction":"body"}`), 200, ".claude/agents/filex.md"},
			{send("PUT /agents/claude/sub-agents/colon", `{"description":"new","instruction":"body"}`), 400, ""},
			{send("PUT /agents/claude/sub-agents/colon", `{"name":"colon2","description":"new","instruction":"body"}`), 400, ""},
			{send("DELETE /agents/codex/sub-agents/old?confirm=true", ""), 200, "-.codex/agents/old.toml"},
			{send("PUT /agents/codex/sub-agents/other", `{"name":"other2","description":"new","instruction":"body"}`), 200, "-.codex/agents/filex.toml +.codex/agents/other2.toml"},
		} {
			var a apiAnswer
			if got := changedAgents(s, func() { a = call(c.call) }); a.status != c.status || got != c.changes {
				return fmt.Sprintf("%s changed %q: %+v", c.call.request, got, a)
			}
		}
		if fault := missing(s.text("home/.codex/agents/other2.toml"), "model = \"m\""); fault != "" {
			return "the rename dropped a key: " + fault
		}
		return missing(s.text("home/.claude/agents/win.md"), "---\r\nname: win\r\ndescription: new\r\n")
	})
}

// realCopy makes the installed skill "one" a folder of the agent's own, as npx
// skills and old versions of aghub do, with an edit of the user's.
func realCopy(rewrite map[string]string) func(*sandbox) {
	return func(s *sandbox) {
		guarded(rewrite, []string{"one", "two"})(s)
		if err := os.Remove(s.at("home/.claude/skills/one")); err != nil {
			s.t.Fatal(err)
		}
		if err := os.Rename(s.at("home/.aghub/one"), s.at("home/.claude/skills/one")); err != nil {
			s.t.Fatal(err)
		}
		s.write(s.at("home/.claude/skills/one/SKILL.md"), skillMD("one", "v1")+myEdit)
	}
}

func TestEditedSkillThatCannotBeHashedIsKept(t *testing.T) {
	const dir = "home/.claude/skills/one"
	for name, extra := range map[string]func(*sandbox){
		"over 256 MiB": func(s *sandbox) {
			s.write(s.at(dir+"/model.bin"), "")
			if err := os.Truncate(s.at(dir+"/model.bin"), 256<<20+1); err != nil {
				s.t.Fatal(err)
			}
		},
		"over 10000 files": func(s *sandbox) {
			for i := range 10_001 {
				s.write(s.at(fmt.Sprintf("%s/.venv/%d", dir, i)), "")
			}
		},
		"unreadable file": func(s *sandbox) {
			s.write(s.at(dir+"/root.txt"), "x")
			testhome.Restrict(s.t, s.at(dir+"/root.txt"), 0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			rewrite := guardUpstream(t)
			fixedDefect(t, all(realCopy(rewrite), extra), func(s *sandbox, bin string) string {
				defer testhome.Unrestrict(s.at("home/.claude"))
				const command = "aghub-cli -g apply-update skills one --yes --overwrite-edits"
				for args, code := range map[string]int{
					"apply-update skills --outdated -g": 0, "apply-update skills --outdated -g --yes": 0,
					guardSync + " -g --update": 0, guardSync + " -g --update --yes": 0, "apply-update skills one -g --yes": 1,
				} {
					r := s.exec(bin, line(args)...)
					if fault := missing(r.stdout+r.stderr, command); r.code != code || fault != "" {
						return fmt.Sprintf("%s: %s: %+v", args, fault, r)
					}
					if s.text(dir+"/SKILL.md") != skillMD("one", "v1")+myEdit {
						return args + " overwrote the edit"
					}
				}
				if s.skillText("two") != skillMD("two", "v2") {
					return "the other skill was not updated"
				}
				if r := s.exec(bin, line("apply-update skills one -g --yes --overwrite-edits --accept-findings")...); r.code != 0 || s.text(dir+"/SKILL.md") != skillMD("one", "v2") {
					return fmt.Sprintf("the advice does not work: %+v", r)
				}
				return ""
			})
		})
	}
}

// What an update could not clear away is not the only copy of anything. The
// Rust build never puts a backup back, so this is about this build alone.
func TestDeletedSkillStaysDeleted(t *testing.T) {
	for _, dir := range []string{"home/.aghub/one", "home/.claude/skills/one"} {
		t.Run(dir, func(t *testing.T) {
			s := newSandbox(t, tempBase(t), "g")
			defer s.wipe()
			defer testhome.Unrestrict(s.at(path.Dir(dir)))
			seed := guarded(guardUpstream(t), []string{"one"})
			if dir != "home/.aghub/one" {
				seed = realCopy(guardUpstream(t))
			}
			seed(s)
			s.write(s.at(dir+"/__pycache__/a.pyc"), "x")
			testhome.Restrict(t, s.at(dir+"/__pycache__"), 0o555)
			if r := s.exec(goBin, line("apply-update skills one -g --yes --overwrite-edits")...); r.code != 0 || s.text(dir+"/SKILL.md") != skillMD("one", "v2") {
				t.Fatalf("%+v", r)
			}
			if left, _ := filepath.Glob(s.at(path.Dir(dir) + "/.aghub-*")); len(left) == 0 {
				t.Fatal("the old copy went, so this shows nothing")
			}
			for _, args := range []string{"delete skills one --all-agents -g --yes", "-g -a claude add skills --name zed --description d", "delete skills zed -g --yes"} {
				if r := s.exec(goBin, line(args)...); r.code != 0 || s.has(dir) {
					t.Fatalf("%s: there %t: %+v", args, s.has(dir), r)
				}
			}
			if r := s.exec(goBin, line("get skills --json -g")...); strings.Contains(r.stdout, "\"one\"") {
				t.Error(r.stdout)
			}
		})
	}
}

func TestRecoverUpdateKilledInTheSwapOfANestedSkill(t *testing.T) {
	rewrite, dead := guardUpstream(t), deadPID
	for _, group := range []string{"team/tools", ".hidden/a/b"} {
		for _, command := range []string{"--outdated", "one"} {
			t.Run(group+" "+command, func(t *testing.T) {
				dir := "home/.claude/skills/" + group
				seed := all(guarded(rewrite, []string{"one"}), put("state/skills/.aghub-mutation.lock", ""), func(s *sandbox) {
					backup := s.at(fmt.Sprintf("%s/.aghub-backup-%d-1", dir, dead))
					s.mkdir(backup)
					if err := os.Rename(s.at("home/.aghub/one"), filepath.Join(backup, "one")); err != nil {
						t.Fatal(err)
					}
					if err := os.Remove(s.at("home/.claude/skills/one")); err != nil {
						t.Fatal(err)
					}
					s.write(s.at(fmt.Sprintf("%s/.aghub-stage-%d-0/skill/SKILL.md", dir, dead)), skillMD("one", "v2"))
				})
				fixedDefect(t, seed, func(s *sandbox, bin string) string {
					r := s.exec(bin, line("-g apply-update skills "+command+" --yes")...)
					left, _ := filepath.Glob(s.at(dir + "/.aghub-*"))
					if r.code != 0 || s.text(dir+"/one/SKILL.md") != skillMD("one", "v2") || len(left) > 0 {
						return fmt.Sprintf("left %v: %+v", left, r)
					}
					return ""
				})
			})
		}
	}
}

func TestGuardPreviewOfAnUpdate(t *testing.T) {
	rewrite := guardUpstream(t)
	for _, args := range []string{"apply-update skills --outdated -g", guardSync + " -g --update"} {
		t.Run(args, func(t *testing.T) {
			fixedDefect(t, guarded(rewrite, []string{"one", "bad", "had"}), func(s *sandbox, bin string) string {
				before := tree(s)
				r := s.exec(bin, line(args)...)
				if fault := missing(r.stdout, "would update: one", "would update: had", "would update — refused: bad", "install.sh:1", "--accept-findings"); r.code != 1 || fault != "" {
					return fmt.Sprintf("%s: %+v", fault, r)
				}
				r = s.exec(bin, line(args+" --json")...)
				if fault := missing(r.stdout, "SKILL_AUDIT_BLOCKED", "\"rule\": \"download-exec\""); r.code != 1 || fault != "" || !json.Valid([]byte(r.stdout)) {
					return fmt.Sprintf("%s: %+v", fault, r)
				}
				if r := s.exec(bin, line(args+" --accept-findings")...); r.code != 0 || !strings.Contains(r.stdout, "would update: bad") {
					return fmt.Sprintf("the flag does not accept it: %+v", r)
				}
				if after := tree(s); after != before {
					return "the preview wrote something\n" + lineDiff(before, after)
				}
				return ""
			})
		})
	}
}

func TestGuardPreviewOfARename(t *testing.T) {
	rewrite := guardUpstream(t)
	const args = "source accept-rename one renamed -g"
	fixedDefect(t, guarded(rewrite, []string{"one"}, "one"), func(s *sandbox, bin string) string {
		for _, more := range []string{"", " --json"} {
			r := s.exec(bin, line(args+more)...)
			yes := s.exec(bin, line(args+more+" --yes")...)
			if r.code != 1 || r != yes || !strings.Contains(r.stdout+r.stderr, "was edited here") {
				return fmt.Sprintf("%+v\n--yes: %+v", r, yes)
			}
		}
		if r := s.exec(bin, line(args+" --overwrite-edits")...); r.code != 0 || !strings.Contains(r.stdout, "would install") {
			return fmt.Sprintf("%+v", r)
		}
		s.write(s.at("home/.aghub/one/SKILL.md"), skillMD("one", "v1"))
		if r := s.exec(bin, line(args)...); r.code != 0 || !strings.Contains(r.stdout, "would install") {
			return fmt.Sprintf("unedited: %+v", r)
		}
		return ""
	})
}

// A second copy of the skill, of which the agents only list the first.
func TestGuardRenameLooksAtEveryCopyItDrops(t *testing.T) {
	rewrite := guardUpstream(t)
	const args = "source accept-rename one renamed -g"
	nested := "home/.claude/skills/team/one"
	seed := all(guarded(rewrite, []string{"one"}), put(nested+"/SKILL.md", skillMD("one", "v1")), put(nested+"/my-notes.md", "mine"))
	check := func(s *sandbox, run func() (bool, string)) string {
		if ok, out := run(); ok || !strings.Contains(out, "SKILL_LOCALLY_EDITED") || s.text(nested+"/my-notes.md") != "mine" ||
			s.skillText("one") == "" || s.has("home/.aghub/renamed") {
			return "the notes are gone, or nothing says that they are in the way: " + out
		}
		if err := os.Remove(s.at(nested + "/my-notes.md")); err != nil {
			t.Fatal(err)
		}
		if ok, out := run(); !ok || s.has(nested) || s.has("home/.aghub/one") || !s.has("home/.aghub/renamed") {
			return "an unedited copy is in the way: " + out
		}
		return ""
	}
	t.Run("cli", func(t *testing.T) {
		fixedDefect(t, seed, func(s *sandbox, bin string) string {
			if r := s.exec(bin, line(args+" --json")...); r.code != 1 || !strings.Contains(r.stdout, "SKILL_LOCALLY_EDITED") {
				return fmt.Sprintf("the preview: %+v", r)
			}
			return check(s, func() (bool, string) {
				r := s.exec(bin, line(args+" --yes --json")...)
				return r.code == 0, r.stdout + r.stderr
			})
		})
	})
	t.Run("api", func(t *testing.T) {
		fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
			return check(s, func() (bool, string) {
				a := call(send("POST /skills/accept-rename", `{"oldName":"one","newName":"renamed","scope":"global","confirm":true}`, tokens()))
				return strings.Contains(a.body, `"success":true`), a.body
			})
		})
	})
}

func TestDeletePreviewOfAMasterNobodyReads(t *testing.T) {
	seed := all(put("home/.aghub/a/SKILL.md", manifest("a")), put("home/.claude/settings.json", "{}"), lockFor("a", "o/r", "github", "https://github.com/o/r"))
	for _, args := range []string{"delete skills a", "delete skills a --json", "-a claude,codex delete skills a", "-a claude,codex delete skills a --json"} {
		t.Run(args, func(t *testing.T) {
			fixedDefect(t, seed, func(s *sandbox, bin string) string {
				before := s.text(globalLockFile)
				for _, yes := range []string{"", " --yes"} {
					r := s.exec(bin, line(args+yes)...)
					out := r.stdout + r.stderr
					if r.code != 1 || !strings.Contains(out, "still stored at") || !strings.Contains(out, "--all-agents") ||
						strings.Contains(out, "PARTIALLY") || strings.Contains(out, "re-run with --yes") || strings.Contains(out, "nothing on disk") {
						return fmt.Sprintf("%q: %+v", yes, r)
					}
					if !s.has("home/.aghub/a/SKILL.md") || s.text(globalLockFile) != before {
						return "something went"
					}
				}
				return ""
			})
		})
	}
	t.Run("api", func(t *testing.T) {
		fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
			dry, wet := call(send("DELETE /agents/claude/skills/a", "")), call(send("DELETE /agents/claude/skills/a?confirm=true", ""))
			if dry.status != wet.status || strings.Replace(dry.body, "\"dry_run\":true", "\"dry_run\":false", 1) != wet.body || !strings.Contains(dry.body, "\"success\":false") {
				return fmt.Sprintf("%+v\n%+v", dry, wet)
			}
			return ""
		})
	})
}

// Of two files that declare one name the first the folder lists is changed, and
// only that one. The Rust build finds the other one in the way, but not in every
// order, which is the file system's: so it is not asked.
func TestUpdatingOneOfTwoSubAgentsOfTheSameName(t *testing.T) {
	file := func(text string) string { return "---\nname: twin\ndescription: " + text + "\n---\nbody\n" }
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	texts := map[string]string{"a.md": file("first"), "b.md": file("second")}
	for name, text := range texts {
		put("home/.claude/agents/"+name, text)(s)
	}
	entries, err := paths.ReadDir(s.at("home/.claude/agents"))
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	first, other := entries[0].Name(), entries[1].Name()
	r := s.exec(goBin, line("-g -a claude update sub-agents twin -d new --json")...)
	if r.code != 0 || !strings.Contains(r.stdout, first) || !strings.Contains(s.text("home/.claude/agents/"+first), "description: new") ||
		s.text("home/.claude/agents/"+other) != texts[other] {
		t.Errorf("%s first: %+v", first, r)
	}
}

func TestSubAgentWithEmptyFrontmatter(t *testing.T) {
	for _, text := range []string{"---\n---\nbody\n", "---\r\n---\r\nbody\r\n", "\uFEFF---\n---\nbody\n"} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			fixedDefect(t, put("home/.claude/agents/bare.md", text), func(s *sandbox, bin string) string {
				r := s.exec(bin, line("-g -a claude update sub-agents bare -d new --json")...)
				if fault := missing(r.stdout+r.stderr, "INVALID_CONFIG", "bare.md", "is empty", "name", "description"); r.code != 1 || fault != "" || s.text("home/.claude/agents/bare.md") != text {
					return fmt.Sprintf("%s: %+v", fault, r)
				}
				return ""
			})
		})
	}
}
