package parity

// The defects of the second review round. fixedDefect also shows that Rust has
// each; what only this build does is checked on it alone.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// publishes serves files as o/g and returns the rewrite of guardUpstream.
func publishes(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	served, work := t.TempDir(), t.TempDir()
	for path, content := range files {
		full := filepath.Join(work, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-qm", "c"},
		{"clone", "-q", "--bare", work, filepath.Join(served, "o", "g.git")}} {
		cmd := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return map[string]string{"https://fixture.invalid/": serveGit(t, served)}
}

// renames runs check with the CLI and with the API, each doing the rename of one
// to renamed.
func renames(t *testing.T, seed func(*sandbox), check func(s *sandbox, preview, rename func(overwrite bool) (bool, string)) string) {
	const args = "source accept-rename one renamed -g --json"
	t.Run("cli", func(t *testing.T) {
		fixedDefect(t, seed, func(s *sandbox, bin string) string {
			run := func(more string) func(bool) (bool, string) {
				return func(overwrite bool) (bool, string) {
					if overwrite {
						more += " --overwrite-edits"
					}
					r := s.exec(bin, line(args+more)...)
					return r.code == 0, r.stdout + r.stderr
				}
			}
			return check(s, run(""), run(" --yes"))
		})
	})
	t.Run("api", func(t *testing.T) {
		fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
			return check(s, nil, func(overwrite bool) (bool, string) {
				a := call(send("POST /skills/accept-rename", fmt.Sprintf(
					`{"oldName":"one","newName":"renamed","scope":"global","confirm":true,"overwriteEdits":%t}`, overwrite), tokens()))
				return strings.Contains(a.body, `"success":true`), a.body
			})
		})
	})
}

// What only has the old skill's folder name is not the old skill.
func TestRenameLeavesOtherSkillsUnderTheOldName(t *testing.T) {
	const slot = "home/.codex/skills/one"
	group := all(put(slot+"/a/SKILL.md", skillMD("a", "mine")), put(slot+"/b/SKILL.md", skillMD("b", "mine")))
	metadata := map[string]string{"skills/renamed/SKILL.md": skillMD("renamed", "v2"), "skills/renamed/metadata.json": "{}"}
	for name, c := range map[string]struct {
		files map[string]string // upstream, nil for guardUpstream's
		there func(*sandbox)
		stays []string
	}{
		"a link to another skill": {there: all(put("home/.aghub/different/SKILL.md", skillMD("different", "mine")), link("home/.aghub/different", slot)),
			stays: []string{slot + "/SKILL.md", "home/.aghub/different/SKILL.md"}},
		"a group of skills":                         {there: group, stays: []string{slot + "/a/SKILL.md", slot + "/b/SKILL.md"}},
		"a group, where edits cannot be told":       {files: metadata, there: group, stays: []string{slot + "/a/SKILL.md", slot + "/b/SKILL.md"}},
		"a folder of another skill":                 {there: put(slot+"/SKILL.md", skillMD("different", "mine")), stays: []string{slot + "/SKILL.md"}},
		"a group with the old skill beside another": {there: all(put(slot+"/one/SKILL.md", skillMD("one", "v1")), put(slot+"/other/SKILL.md", skillMD("other", "mine"))), stays: []string{slot + "/other/SKILL.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			rewrite := guardUpstream(t)
			if c.files != nil {
				rewrite = publishes(t, c.files)
			}
			for _, overwrite := range []bool{false, true} {
				t.Run(fmt.Sprint(overwrite), func(t *testing.T) {
					renames(t, all(guarded(rewrite, []string{"one"}), c.there), func(s *sandbox, preview, rename func(bool) (bool, string)) string {
						if preview != nil {
							if ok, out := preview(overwrite); !ok {
								return "the preview: " + out
							}
						}
						if ok, out := rename(overwrite); !ok || !s.has("home/.aghub/renamed") {
							return out
						}
						for _, path := range c.stays {
							if s.text(path) == "" {
								return path + " is gone"
							}
						}
						if s.has("home/.aghub/one") || s.has("home/.claude/skills/one") || s.has(slot+"/one") {
							return "the old skill is still there"
						}
						return ""
					})
				})
			}
		})
	}
}

// The Master folder of the old name can hold another skill too.
func TestRenameLeavesAnotherMasterUnderTheOldName(t *testing.T) {
	rewrite := guardUpstream(t)
	seed := all(guarded(rewrite, []string{"one"}), func(s *sandbox) {
		if err := os.Remove(s.at("home/.claude/skills/one")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(s.at("home/.aghub/one"), s.at("home/.claude/skills/one")); err != nil {
			t.Fatal(err)
		}
		s.write(s.at("home/.aghub/one/SKILL.md"), skillMD("different", "mine"))
		dirLink(s, s.at("home/.aghub/one"), s.at("home/.codex/skills/other"))
	})
	renames(t, seed, func(s *sandbox, _, rename func(bool) (bool, string)) string {
		if ok, out := rename(true); !ok || s.has("home/.claude/skills/one/SKILL.md") && s.text("home/.claude/skills/one/SKILL.md") == skillMD("one", "v1") {
			return out
		}
		if s.text("home/.aghub/one/SKILL.md") == "" || s.text("home/.codex/skills/other/SKILL.md") == "" {
			return "the other Master is gone"
		}
		return ""
	})
}

// A copy that is still as the lock recorded it tells about the others, whatever
// the new source ships.
func TestRenameComparesWithAnUneditedCopy(t *testing.T) {
	const nested = "home/.claude/skills/team/one"
	rewrite := publishes(t, map[string]string{"skills/renamed/SKILL.md": skillMD("renamed", "v2"), "skills/renamed/metadata.json": "{}"})
	seed := all(guarded(rewrite, []string{"one"}), put(nested+"/SKILL.md", skillMD("one", "v1")), put(nested+"/notes.md", "mine"))
	renames(t, seed, func(s *sandbox, preview, rename func(bool) (bool, string)) string {
		for _, run := range []func(bool) (bool, string){preview, rename} {
			if run == nil {
				continue
			}
			if ok, out := run(false); ok || !strings.Contains(out, "SKILL_LOCALLY_EDITED") || s.text(nested+"/notes.md") != "mine" || s.skillText("one") == "" {
				return "the notes are gone, or nothing says that they are in the way: " + out
			}
		}
		if err := os.Remove(s.at(nested + "/notes.md")); err != nil {
			t.Fatal(err)
		}
		if ok, out := rename(false); !ok || s.has(nested) {
			return "an unedited copy is in the way: " + out
		}
		return ""
	})
}

// A preview gives the refusal of --yes, and its exit code.
func TestPreviewsRefuseWhatTheWriteRefuses(t *testing.T) {
	rewrite := guardUpstream(t)
	drop := func(paths ...string) func(*sandbox) {
		return func(s *sandbox) {
			for _, path := range paths {
				if err := os.RemoveAll(s.at(path)); err != nil {
					s.t.Fatal(err)
				}
			}
		}
	}
	const master, copied = "home/.aghub/one", "home/.claude/skills/one"
	one := guarded(rewrite, []string{"one"})
	updates := []string{"apply-update skills --outdated -g", guardSync + " -g --update", guardSync + " -g --update --skill one"}
	for name, c := range map[string]struct {
		seed     func(*sandbox)
		commands []string
		says     string
	}{
		"only the lock is left": {all(one, drop(master, copied)), updates, "no installed copy was found"},
		"only the lock is left, forced": {all(one, drop(master, copied)),
			[]string{updates[0] + " --overwrite-edits --accept-findings"}, "no installed copy was found"},
		"a copy beside the Master": {all(one, drop(copied), put(copied+"/SKILL.md", skillMD("one", "v1")+myEdit)), updates, "different installed copy alongside its Master"},
		"a link out of the roots": {all(one, drop(master, copied), put("elsewhere/one/SKILL.md", skillMD("one", "v1")), link("elsewhere/one", copied)),
			updates, "not a skill directory under allowed skill roots"},
		"a source that does not parse": {guarded(publishes(t, map[string]string{"skills/one/SKILL.md": "---\nname: [one\n---\nv2\n"}), []string{"one"}),
			updates[:1], "failed to parse fetched skill"},
		"a rename nobody has": {all(one, drop(copied)), []string{"source accept-rename one renamed -g", "source accept-rename one renamed -g --overwrite-edits"},
			"no installed copy was found"},
		"a rename for an agent that is off": {all(one, settings(`{"enabled":["codex","cursor"]}`)), []string{"source accept-rename one renamed -g"},
			"no installed copy was found"},
		"deleting a Master without its SKILL.md": {all(one, drop(copied, master+"/SKILL.md"), put(master+"/personal.md", "mine")),
			[]string{"delete skills one --all-agents -g", "delete skills one -g"}, "by hand"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, command := range c.commands {
				for _, json := range []string{"", " --json"} {
					t.Run(command+json, func(t *testing.T) {
						fixedDefect(t, c.seed, func(s *sandbox, bin string) string {
							before := tree(s)
							for _, yes := range []string{"", " --yes"} {
								r := s.exec(bin, line(command+json+yes)...)
								if out := r.stdout + r.stderr; r.code != 1 || !strings.Contains(out, c.says) {
									return fmt.Sprintf("%q: %+v", yes, r)
								}
								if after := s.text(master+"/personal.md") + s.skillText("one") + s.text(copied+"/SKILL.md"); yes == "" && tree(s) != before || strings.Contains(after, "v2") {
									return yes + " wrote something: " + lineDiff(before, tree(s))
								}
							}
							return ""
						})
					})
				}
			}
		})
	}
	t.Run("api", func(t *testing.T) {
		seed := all(one, drop(copied, master+"/SKILL.md"), put(master+"/personal.md", "mine"))
		fixedAPIDefect(t, seed, func(s *sandbox, call func(apiCall) apiAnswer) string {
			dry := call(send("DELETE /agents/claude/skills/one?all_agents=true", ""))
			wet := call(send("DELETE /agents/claude/skills/one?all_agents=true&confirm=true", ""))
			if dry.status != wet.status || strings.Replace(dry.body, "\"dry_run\":true", "\"dry_run\":false", 1) != wet.body ||
				!strings.Contains(dry.body, "\"success\":false") || s.text(master+"/personal.md") != "mine" {
				return fmt.Sprintf("%+v\n%+v", dry, wet)
			}
			return ""
		})
	})
}

// Rust names every backup "target". Rust never puts one back, so this is about
// this build alone.
func TestSkillWithARustBackupStaysDeleted(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	for _, c := range []struct{ dir, backup string }{
		{"home/.aghub/one", "home/.aghub"}, {"home/.claude/skills/one", "home/.claude/skills"}, {"home/.claude/skills/team/one", "home/.claude/skills"},
	} {
		t.Run(c.dir, func(t *testing.T) {
			s := newSandbox(t, tempBase(t), "g")
			defer s.wipe()
			s.write(s.at("home/.claude/settings.json"), "{}")
			s.write(s.at(c.dir+"/SKILL.md"), skillMD("one", "v2"))
			left := fmt.Sprintf("%s/.aghub-backup-%d-1", c.backup, deadPID(t))
			s.write(s.at(left+"/target/SKILL.md"), skillMD("one", "v1"))
			for _, args := range []string{"delete skills one --all-agents -g --yes", "-g -a claude add skills --name zed --description d"} {
				r := s.exec(goBin, line(args)...)
				out := s.exec(goBin, line("get skills --json -g")...)
				if r.code != 0 || s.has(left) || s.has("home/.aghub/one") || strings.Contains(out.stdout, "\"one\"") {
					t.Fatalf("%s: %+v\n%s", args, r, tree(s))
				}
			}
		})
	}
}

// Two refs of one source: the import an error names is about its own skills, and
// asks for no more than the command did.
func TestTheNamedImportKeepsToItsRef(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	g := newFakeGithub(t)
	first := g.commit("r", skillFiles("v1"))
	if _, err := g.git("r", "branch", "stable", first); err != nil {
		t.Fatal(err)
	}
	second := g.commit("r", map[string]string{"skills/alpha/SKILL.md": skillMD("alpha", "v2"), "skills/beta/SKILL.md": skillMD("beta", "v2")})
	everything := policy{block: map[string]bool{"github.com": true, "api.github.com": true, "codeload.github.com": true, "raw.githubusercontent.com": true}}
	base := tempBase(t)
	for _, c := range []struct {
		args, flags string
		edited      bool
		alpha       string // after the import
	}{
		{args: "check skills --online -g", alpha: "v1"},
		{args: "apply-update skills --outdated -g", alpha: "v1"},
		{args: "apply-update skills --outdated -g --yes", flags: " --yes", alpha: "v2"},
		{args: "apply-update skills --outdated -g --yes --overwrite-edits --accept-findings", flags: " --yes --overwrite-edits --accept-findings", edited: true, alpha: "v2"},
		{args: "apply-update skills alpha -g --yes --overwrite-edits", flags: " --yes --overwrite-edits", edited: true, alpha: "v2"},
		{args: guardlessSync + " --ref main --skill alpha --update --yes --accept-findings", flags: " --yes --accept-findings", alpha: "v2"},
		{args: guardlessSync + " --ref main --skill alpha --update", alpha: "v1"},
	} {
		t.Run(c.args, func(t *testing.T) {
			s := g.sandbox(t, base, "g", network{git: "fails", policy: everything})
			defer s.wipe()
			zip := func(commit, ref string) string {
				file := filepath.Join(s.Root, "r-"+ref+".zip")
				s.write(file, string(g.zip("r", commit, "r-"+ref)))
				return file
			}
			succeed(s, "source sync o/r -g --ref main --install-missing --skill alpha --yes --archive "+zip(first, "main"))
			succeed(s, "source sync o/r -g --ref stable --install-missing --skill beta --yes --archive "+zip(first, "stable"))
			if c.edited {
				s.write(s.at("home/.aghub/alpha/SKILL.md"), skillMD("alpha", "v1")+myEdit)
			}
			r := s.exec(goBin, line(c.args)...)
			const start = "aghub-cli -g source sync https://github.com/o/r --archive <file.zip> --ref "
			commands := map[string]string{}
			for text := range strings.Lines(r.stderr + r.stdout) {
				if _, command, ok := strings.Cut(strings.TrimSpace(text), start); ok {
					ref, rest, _ := strings.Cut(command, " ")
					commands[ref] = rest
				}
			}
			if want := "--update --skill alpha" + c.flags; commands["main"] != want {
				t.Fatalf("%q, want %q: %+v", commands["main"], want, r)
			}
			if strings.Contains(c.args, "check") || strings.Contains(c.args, "--outdated") {
				if want := "--update --skill beta" + c.flags; commands["stable"] != want {
					t.Errorf("%q, want %q: %+v", commands["stable"], want, r)
				}
			}
			succeed(s, "-g source sync https://github.com/o/r --archive "+zip(second, "main")+" --ref main "+commands["main"])
			if !strings.Contains(s.skillText("alpha"), c.alpha) || !strings.Contains(s.skillText("beta"), "v1") {
				t.Errorf("alpha %s\nbeta %s", s.skillText("alpha"), s.skillText("beta"))
			}
		})
	}
}

const guardlessSync = "source sync o/r -g"
