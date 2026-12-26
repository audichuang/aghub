package parity

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	aghubskill "github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// TestSourceSyncBrokenState compares the warnings of damaged aghub state.
func TestSourceSyncBrokenState(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	rewrite := map[string]string{"https://fixture.invalid/": newUpstream(t).url}
	git := func(s *sandbox) { gitSandbox(s, rewrite) }
	const sync = "source sync https://fixture.invalid/o/r.git"
	cases := []skillWriteCase{
		{name: "no rows", fixture: git, steps: []skillStep{
			run(sync + " -g --skill nope"),
			run(sync + " -g --skill nope --json"),
		}},
		{name: "unreadable agent settings", fixture: all(git, func(s *sandbox) {
			s.write(filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json"), "{bad")
		}), steps: []skillStep{
			run(sync + " -g --install-missing -a all --skill alpha"),
		}},
	}
	for name, content := range map[string]string{
		"empty": "", "blank": " \n", "text": "nope", "comment": "// c\n{}", "array": "[]", "no skills": `{"version":3}`,
		"bom": "\ufeff" + `{"version":3,"skills":{}}`, "conflict": "<<<<<<< HEAD\n",
	} {
		for scope, fixture := range map[string]func(*sandbox){
			"-g": func(s *sandbox) { globalLock(s, content) },
			"-p": func(s *sandbox) {
				inProjectDir(s)
				s.write(filepath.Join(s.Project, "skills-lock.json"), content)
			},
		} {
			cases = append(cases, skillWriteCase{name: name + " lock " + scope, fixture: all(git, fixture), steps: []skillStep{
				run(sync + " " + scope),
				run(sync + " " + scope + " --install-missing"),
				run(sync + " " + scope + " --install-missing -a claude,cursor --yes"),
				run(sync + " " + scope + " --update --yes --json"),
				run("apply-update skills --outdated " + scope + " --yes"),
				run("apply-update skills alpha " + scope + " --yes --json"),
				run("source accept-rename older newer " + scope + " --yes"),
			}})
		}
	}
	// An update meets a file or directory it may not read, list or empty.
	installed := func(s *sandbox) {
		for _, name := range []string{"alpha", "older"} {
			s.write(filepath.Join(s.Home, ".aghub", name, "SKILL.md"), skillMD(name, "v1"))
			dirLink(s, filepath.Join(s.Home, ".aghub", name), filepath.Join(s.Home, ".claude", "skills", name))
		}
		s.write(filepath.Join(s.Home, ".aghub", "alpha", "assets", "a"), "x")
		a, b := entry("alpha", "r"), entry("older", "r")
		var err error
		// Of both files: one the lock does not know would be the user's.
		if a.hash, err = aghubskill.FolderHash(s.at("home/.aghub/alpha")); err != nil {
			t.Fatal(err)
		}
		b.hash = hashOf(t, skillMD("older", "v1"))
		lockGlobal(s, a, b)
	}
	for name, deny := range map[string]func(*sandbox){
		"unreadable sibling manifest": skillReadOnly("home/.aghub/older/SKILL.md", 0),
		"unreadable own manifest":     skillReadOnly("home/.aghub/alpha/SKILL.md", 0),
		"unreadable sibling folder":   skillReadOnly("home/.aghub/older", 0),
		"unreadable store":            skillReadOnly("home/.aghub", 0),
	} {
		steps := []skillStep{
			run("apply-update skills alpha -g --yes --json"),
			run("apply-update skills --outdated -g --yes"),
			run("apply-update skills --outdated -g --yes --json"),
			run(sync + " -g --update --yes"),
			run(sync + " -g --update --yes --json"),
			run(sync + " -g --install-missing --yes --json"),
		}
		// There Windows still reads the manifest in the folder, so Go says why it
		// cannot compare the skill: TestSkillThatCannotBeCompared.
		if runtime.GOOS != "windows" || name != "unreadable sibling folder" {
			steps = append(steps, run("source accept-rename older newer -g --yes --json"))
		}
		cases = append(cases, skillWriteCase{name: name, fixture: all(git, installed, deny), steps: steps})
	}
	stuck := all(git, installed, skillReadOnly("home/.aghub/older", 0o500))
	if rename := "source accept-rename older newer -g --yes --json"; runtime.GOOS != "windows" {
		cases = append(cases, skillWriteCase{name: "old master cannot be emptied", fixture: stuck, steps: []skillStep{run(rename)}})
	} else {
		// Windows lets go of the name of a folder it cannot empty.
		t.Run("old master cannot be emptied", func(t *testing.T) {
			fixedDefect(t, stuck, func(s *sandbox, bin string) string {
				r := s.exec(bin, line(rename)...)
				if r.code != 0 || !s.has("home/.aghub/newer") || s.has("home/.aghub/older") || !strings.Contains(r.stderr, "failed to remove") {
					return fmt.Sprintf("%+v", r)
				}
				return ""
			})
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// A swap temp carries the process id and a counter.
var swapTemp = regexp.MustCompile(`(\.aghub-(?:stage|backup))-\d+-(\d+)`)
var backupName = regexp.MustCompile(`(-PID-1[/\\])target\b`)

// TestSourceSyncLeftovers leaves a replaced copy that cannot be deleted, and
// compares the warning and what stays behind.
func TestSourceSyncLeftovers(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	rewrite := map[string]string{"https://fixture.invalid/": newUpstream(t).url}
	for _, command := range []string{
		"apply-update skills alpha -g --yes --json",
		"apply-update skills --outdated -g --yes",
		"source sync https://fixture.invalid/o/r.git -g --update --yes",
	} {
		t.Run(command, func(t *testing.T) {
			base := tempBase(t)
			// The copy that cannot be deleted has moved since it was restricted.
			t.Cleanup(func() { testhome.Unrestrict(base) })
			one := func(name, bin string) (result, string) {
				s := newSandbox(t, base, name)
				gitSandbox(s, rewrite)
				s.write(filepath.Join(s.Home, ".aghub", "alpha", "SKILL.md"), skillMD("alpha", "v1"))
				dirLink(s, filepath.Join(s.Home, ".aghub", "alpha"), filepath.Join(s.Home, ".claude", "skills", "alpha"))
				s.write(filepath.Join(s.Home, ".aghub", "alpha", "assets", "a"), "x")
				a := entry("alpha", "r")
				var err error
				// Of both files: one the lock does not know would be the user's.
				if a.hash, err = aghubskill.FolderHash(s.at("home/.aghub/alpha")); err != nil {
					t.Fatal(err)
				}
				lockGlobal(s, a)
				skillReadOnly("home/.aghub/alpha/assets", 0o500)(s)
				r := s.exec(bin, line(command)...)
				// Go says by the name that the old copy may go.
				clean := func(out string) string {
					return strings.ReplaceAll(swapTemp.ReplaceAllString(out, "$1-PID-$2"), ".aghub-backup-PID-1", ".aghub-stage-PID-1")
				}
				r.stdout, r.stderr = clean(s.printed(r.stdout)), clean(s.printed(r.stderr))
				// Go names the backup for the skill, so that a later run can restore it.
				files := backupName.ReplaceAllString(clean(s.normalize(tree(s))), "${1}alpha")
				s.wipe() // the next run shares the profile
				return r, files
			}
			want, wantTree := one("o", oracleBin)
			got, gotTree := one("g", goBin)
			if got != want {
				t.Errorf("output differs\n--- oracle\n%+v\n--- go\n%+v", want, got)
			}
			if gotTree != wantTree {
				t.Errorf("files differ\n--- oracle\n%s--- go\n%s", wantTree, gotTree)
			}
		})
	}
}
