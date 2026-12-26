package parity

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// Old defects of the Rust build that this one fixes, each on what a killed run,
// a full disk or a folder that cannot go leaves. check returns what is wrong,
// and the Rust build must fail it too: a check it passes shows nothing.
func fixedDefect(t *testing.T, seed func(*sandbox), check func(s *sandbox, bin string) string) {
	t.Helper()
	base := tempBase(t)
	t.Cleanup(func() { testhome.Unrestrict(base) })
	one := func(name, bin string) string {
		s := newSandbox(t, base, name)
		defer s.wipe()
		// Not the whole home: on Windows that is the real profile.
		defer testhome.Unrestrict(filepath.Join(s.Home, ".aghub"))
		if runtime.GOOS != "windows" && !strings.HasPrefix(s.Home, base) {
			t.Fatal("HOME is not temporary: ", s.Home)
		}
		seed(s)
		return check(s, bin)
	}
	if fault := one("g", goBin); fault != "" {
		t.Error(fault)
	}
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	if fault := one("o", oracleBin); fault == "" {
		t.Error("the Rust build passes this check")
	} else {
		t.Log("Rust: ", fault)
	}
}

func (s *sandbox) text(rel string) string {
	content, _ := os.ReadFile(s.at(rel))
	return string(content)
}

func (s *sandbox) has(rel string) bool { _, err := os.Lstat(s.at(rel)); return err == nil }

// The content is in place and the lock entry is still the old one.
func TestRecoverUpdateKilledBeforeTheLock(t *testing.T) {
	rewrite := map[string]string{"https://fixture.invalid/": newUpstream(t).url}
	old, now := skillMD("beta", "v1"), skillMD("beta", "v2")
	for _, scope := range []string{"-g", "-p"} {
		for _, command := range []string{
			"apply-update skills --outdated --yes --json",
			"source sync https://fixture.invalid/o/r.git --update --yes --json",
		} {
			t.Run(scope+" "+command, func(t *testing.T) {
				lockFile, dir := "state/skills/.skill-lock.json", "home"
				seed := func(s *sandbox) {
					gitSandbox(s, rewrite)
					e := entry("beta", "r")
					e.hash = hashOf(t, old)
					if scope == "-g" {
						lockGlobal(s, e)
					} else {
						lockFile, dir = "proj/skills-lock.json", "proj"
						s.Dir = s.Project
						projectLock(s, e)
					}
					s.write(s.at(dir+"/.aghub/beta/SKILL.md"), now)
					s.write(s.at(dir+"/.aghub/beta/ref.txt"), "reference\n")
					dirLink(s, s.at(dir+"/.aghub/beta"), s.at(dir+"/.claude/skills/beta"))
				}
				fixedDefect(t, seed, func(s *sandbox, bin string) string {
					stale := hashOf(t, old)
					r := s.exec(bin, line(scope+" "+command)...)
					if after := s.text(lockFile); r.code != 0 || strings.Contains(after, stale) || !strings.Contains(after, "beta") {
						return fmt.Sprintf("the lock entry is still old: %+v\n%s", r, after)
					}
					settled := s.text(lockFile)
					if r := s.exec(bin, line(scope+" "+command)...); r.code != 0 || timestamp.ReplaceAllString(s.text(lockFile), "") != timestamp.ReplaceAllString(settled, "") {
						return fmt.Sprintf("the second run is not a no-op: %+v", r)
					}
					return ""
				})
			})
		}
	}
}

// killedSwap is an update killed after it moved the old folder away: the only
// copy is in the backup, and the agent's link dangles.
func killedSwap(t *testing.T, dead int, dir string) func(*sandbox) {
	return func(s *sandbox) {
		e := entry("beta", "r")
		e.hash = hashOf(t, skillMD("beta", "v1"))
		if dir == "home" {
			lockGlobal(s, e)
			put("state/skills/.aghub-mutation.lock", "")(s)
		} else {
			projectLock(s, e)
			put("proj/.agents/.aghub-mutation.lock", "")(s)
		}
		put(dir+"/.aghub/beta/SKILL.md", skillMD("beta", "v1"))(s)
		link(dir+"/.aghub/beta", dir+"/.claude/skills/beta")(s)
		put(fmt.Sprintf("%s/.aghub/.aghub-stage-%d-0/skill/SKILL.md", dir, dead), skillMD("beta", "v2"))(s)
		backup := s.at(fmt.Sprintf("%s/.aghub/.aghub-backup-%d-1", dir, dead))
		s.mkdir(backup)
		if err := os.Rename(s.at(dir+"/.aghub/beta"), filepath.Join(backup, "beta")); err != nil {
			t.Fatal(err)
		}
	}
}

// clean is what is wrong with the store after the rerun, "" if nothing.
func clean(s *sandbox, dir, want string) string {
	if got := s.text(dir + "/.claude/skills/beta/SKILL.md"); got != want {
		return fmt.Sprintf("the agent reads %q", got)
	}
	entries, _ := os.ReadDir(s.at(dir + "/.aghub"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			return "still there: " + e.Name()
		}
	}
	return ""
}

func TestRecoverUpdateKilledInTheSwap(t *testing.T) {
	rewrite, dead := map[string]string{"https://fixture.invalid/": newUpstream(t).url}, deadPID(t)
	for args, want := range map[string]string{
		"-g apply-update skills --outdated --yes":                       skillMD("beta", "v2"),
		"-g apply-update skills beta --yes --json":                      skillMD("beta", "v2"),
		"-p apply-update skills --outdated --yes --json":                skillMD("beta", "v2"),
		"-p apply-update skills beta --yes":                             skillMD("beta", "v2"),
		"-g source sync https://fixture.invalid/o/r.git --update --yes": skillMD("beta", "v2"),
		"-g -a claude update skills beta --description fresh":           "fresh",
		"-g transfer skill --from-agent claude --name beta --to cursor": "",
	} {
		t.Run(args, func(t *testing.T) {
			dir := "home"
			if strings.HasPrefix(args, "-p") {
				dir = "proj"
			}
			fixedDefect(t, all(func(s *sandbox) { gitSandbox(s, rewrite) }, killedSwap(t, dead, dir)), func(s *sandbox, bin string) string {
				if r := s.exec(bin, line(args)...); r.code != 0 {
					return fmt.Sprintf("%+v", r)
				}
				if now := s.text(dir + "/.claude/skills/beta/SKILL.md"); want == "" || strings.Contains(now, want) {
					want = now
				}
				return clean(s, dir, want)
			})
		})
	}
}

// Leftovers go although the command finds nothing to write.
func TestSweepWithNothingToDo(t *testing.T) {
	rewrite, dead := map[string]string{"https://fixture.invalid/": newUpstream(t).url}, deadPID(t)
	now := skillMD("beta", "v2")
	seed := func(s *sandbox) {
		gitSandbox(s, rewrite)
		killedSwap(t, dead, "home")(s)
		put("home/.aghub/beta/SKILL.md", now)(s)
		put("home/.aghub/beta/ref.txt", "reference\n")(s)
	}
	for _, args := range []string{
		"apply-update skills --outdated -g --yes",
		"source sync https://fixture.invalid/o/r.git -g --update --yes",
	} {
		t.Run(args, func(t *testing.T) {
			fixedDefect(t, seed, func(s *sandbox, bin string) string {
				// The first run may still record the hash; the second has nothing to do.
				s.exec(bin, line(args)...)
				killed := fmt.Sprintf("home/.aghub/.aghub-stage-%d-7/skill/SKILL.md", dead)
				put(killed, now)(s)
				if r := s.exec(bin, line(args)...); r.code != 0 || !strings.Contains(r.stdout, "Nothing to") {
					return fmt.Sprintf("%+v", r)
				}
				return clean(s, "home", now)
			})
		})
	}
}

func TestDeleteAMasterThatStays(t *testing.T) {
	const lockFile = "state/skills/.skill-lock.json"
	inside := put("home/.aghub/a/sub/f", "x")
	stuck := map[string]func(*sandbox){"inside": all(inside, skillReadOnly("home/.aghub/a/sub", 0o555))}
	free := map[string]string{"inside": "home/.aghub/a/sub"}
	if runtime.GOOS == "windows" { // which deletes no file that another program has open
		stuck["open"], free["open"] = inside, "home/.aghub/a/SKILL.md"
		stuck["half open"], free["half open"] = inside, "home/.aghub/a/sub/f"
	} else { // Windows deletes a folder by its own right, not its parent's
		stuck["store"], free["store"] = skillReadOnly("home/.aghub", 0o555), "home/.aghub"
	}
	// Linux needs root for the like of it, chattr +i.
	flags := func(s *sandbox, flag string) {
		if out, err := exec.Command("chflags", flag, s.at("home/.aghub/a/sub/f")).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if runtime.GOOS == "darwin" {
		stuck["locked"], free["locked"] = all(inside, func(s *sandbox) {
			flags(s, "uchg")
			t.Cleanup(func() { exec.Command("chflags", "nouchg", s.at("home/.aghub/a/sub/f")).Run() })
		}), "home/.aghub/a/sub/f"
	}
	for where, restrict := range stuck {
		for _, args := range []string{"delete skills a --yes --json", "delete skills a --yes", "delete skills a --all-agents --yes --json"} {
			t.Run(where+" "+args, func(t *testing.T) {
				held := strings.Contains(where, "open")
				fixedDefect(t, all(onlyClaude, restrict), func(s *sandbox, bin string) string {
					release := func() { testhome.Unrestrict(s.at(free[where])) }
					if where == "locked" {
						release = func() { flags(s, "nouchg") }
						defer func() { exec.Command("chflags", "-R", "nouchg", s.at("home/.aghub")).Run() }() // before the wipe
					}
					if held {
						handle, err := holdFile(s.at(free[where]), false)
						if err != nil {
							t.Fatal(err)
						}
						release = func() { handle.Close() }
						defer release()
					}
					for try := 1; try <= 2; try++ {
						r := s.exec(bin, line(args)...)
						if out := s.printed(r.stdout + r.stderr); r.code != 1 || !strings.Contains(out, ".aghub") {
							return fmt.Sprintf("delete %d does not say what stays: %+v", try, r)
						}
						if !s.has("home/.aghub/a/SKILL.md") || !s.has("home/.claude/skills/a") || !strings.Contains(s.text(lockFile), `"a"`) {
							return fmt.Sprintf("delete %d took a part away", try)
						}
					}
					release()
					if r := s.exec(bin, line(args)...); r.code != 0 || s.has("home/.aghub/a") || s.has("home/.claude/skills/a") || strings.Contains(s.text(lockFile), `"a"`) {
						return fmt.Sprintf("the last delete does not finish: %+v", r)
					}
					return ""
				})
			})
		}
	}
}

// What Rust's own half delete left: no link, but the Master and its entry.
func TestDeleteAMasterNobodyReads(t *testing.T) {
	const lockFile = "state/skills/.skill-lock.json"
	fixedDefect(t, all(put("home/.aghub/a/SKILL.md", manifest("a")), lockFor("a", "o/r", "github", "https://github.com/o/r")), func(s *sandbox, bin string) string {
		r := s.exec(bin, line("delete skills a --yes")...)
		if r.code != 1 || !strings.Contains(r.stderr, "--all-agents") {
			return fmt.Sprintf("it does not say what stays: %+v", r)
		}
		if r := s.exec(bin, line("delete skills a --all-agents --yes")...); r.code != 0 || s.has("home/.aghub/a") || strings.Contains(s.text(lockFile), `"a"`) {
			return fmt.Sprintf("the named command does not finish: %+v", r)
		}
		return ""
	})
}

func fullDiskAdd(t *testing.T) {
	t.Helper()
	fixedDefect(t, source, func(s *sandbox, bin string) string {
		s.Vars[asCLI] = oracleVersion
		for _, more := range []string{"", " --json", " --name other", " --name other --json"} {
			args := s.line("add skills --from <ROOT>/src/pk" + more)
			r := s.exec("/bin/sh", append([]string{"-c", `trap "" XFSZ; ulimit -f 0; exec "$0" "$@"`, bin}, args...)...)
			out := r.stdout + r.stderr
			if r.code != 1 || strings.Contains(out, "already exists") || !strings.Contains(out, "File too large") {
				return fmt.Sprintf("%q: %+v", more, r)
			}
			if left, _ := os.ReadDir(s.at("home/.aghub")); len(left) != 0 {
				return fmt.Sprintf("%q left %v", more, left)
			}
		}
		return ""
	})
}

func TestFullDiskIsNamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	if runtime.GOOS != "darwin" { // where Rust clones the files, which needs no room
		t.Run("add", fullDiskAdd)
	}
	// The volume of the clone is full; TestStrictDiskFull fills a real one.
	for _, command := range []string{"apply-update skills --outdated -g --yes", "apply-update skills --outdated -g --yes --json"} {
		t.Run(command, func(t *testing.T) {
			s := newSandbox(t, tempBase(t), "g")
			defer s.wipe()
			lockGlobal(s, entry("alpha", "r"))
			installGlobal(s, "alpha", skillMD("alpha", "v1"))
			s.write(filepath.Join(s.Root, "bin", "git"), "#!/bin/sh\necho 'fatal: write error: No space left on device' >&2\nexit 128\n")
			if err := os.Chmod(filepath.Join(s.Root, "bin", "git"), 0o755); err != nil {
				t.Fatal(err)
			}
			s.Vars["PATH"] = filepath.Join(s.Root, "bin") + ":" + s.Vars["PATH"]
			if r := s.exec(goBin, line(command)...); r.code != 1 || !strings.Contains(r.stdout+r.stderr, "the disk is full") || strings.Contains(r.stdout+r.stderr, "(network)") {
				t.Errorf("%+v", r)
			}
		})
	}
}

// deadPID is a process that has just ended.
func deadPID(t *testing.T) int {
	cmd := exec.Command(goBin, "--version")
	_ = cmd.Run() // its exit code does not matter
	if cmd.Process == nil {
		t.Fatal("it did not start")
	}
	return cmd.Process.Pid
}

func TestSweepAfterKilledRuns(t *testing.T) {
	dead, live := deadPID(t), os.Getpid()
	at := func(format string, pid int) string { return fmt.Sprintf(format, pid) }
	ours := []string{
		at("home/.aghub/.aghub-stage-%d-3/SKILL.md", dead),
		at("home/.claude/skills/.aghub-stage-%d-0/x", dead),
		at("home/.aghub/.tmp-aghub-%d-12345", dead),
		at("home/.claude/.tmp-aghub-%d-77", dead),
		at("state/skills/.lock-aghub-%d-123", dead),
		at("app/.tmp-aghub-%d-9", dead),
	}
	others := []string{
		at("home/.aghub/.aghub-stage-%d-3/SKILL.md", live),
		at("home/.aghub/.tmp-aghub-%d-5", live),
		at("home/.aghub/.aghub-stage-%d-3-mine/x", dead),
		at("home/.aghub/.aghub-stage-%d/x", dead),
		at("home/.aghub/my.aghub-stage-%d-3/x", dead),
		at("home/.aghub/.tmp-aghub-%d-a.b", dead),
		at("home/.aghub/.tmp-aghub-%d-4/a-folder", dead),
		"home/.aghub/.tmpA1b2C3",
		"home/.aghub/.aghub-stage-x-3/x",
		"home/.claude/agents/notes.aghub-tomb",
	}
	seed := func(s *sandbox) {
		for _, rel := range append(ours, others...) {
			put(rel, "x")(s)
		}
		// Only copies: a skill that an update, and one that a delete had moved.
		put(at("home/.aghub/.aghub-backup-%d-1/moved/SKILL.md", dead), manifest("moved"))(s)
		put(at("home/.aghub/.aghub-backup-%d-2/target/SKILL.md", dead), manifest("rusty"))(s)
		put(at("home/.aghub/.aghub-backup-%d-4/target/notes.txt", dead), "not a skill")(s)
		// The new copy is in place, so the old one goes.
		put(at("home/.aghub/.aghub-backup-%d-5/done/SKILL.md", dead), manifest("done", "author: old"))(s)
		put("home/.aghub/done/SKILL.md", manifest("done"))(s)
		put("home/.claude/agents/parked.md.aghub-tomb", manifest("parked"))(s)
	}
	fixedDefect(t, seed, func(s *sandbox, bin string) string {
		if r := s.exec(bin, line("add skills --name new")...); r.code != 0 {
			return fmt.Sprintf("%+v", r)
		}
		for _, rel := range others {
			if !s.has(rel) {
				return "removed what is not a leftover: " + rel
			}
		}
		for _, rel := range ours {
			if s.has(rel) {
				return "still there: " + rel
			}
		}
		for rel, want := range map[string]string{
			"home/.aghub/moved/SKILL.md": manifest("moved"), "home/.aghub/rusty/SKILL.md": manifest("rusty"),
			"home/.aghub/done/SKILL.md": manifest("done"), "home/.claude/agents/parked.md": manifest("parked"),
			at("home/.aghub/.aghub-backup-%d-4/target/notes.txt", dead): "not a skill",
		} {
			if s.text(rel) != want {
				return rel + ": " + s.text(rel)
			}
		}
		for _, n := range []int{1, 2, 5} {
			if s.has(at("home/.aghub/.aghub-backup-%d-", dead) + fmt.Sprint(n)) {
				return fmt.Sprint("backup ", n, " is still there")
			}
		}
		return ""
	})
}

// A read command holds no lock, so it must not clear anything away.
func TestReadingSweepsNothing(t *testing.T) {
	s := newSandbox(t, tempBase(t), "g")
	defer s.wipe()
	left := fmt.Sprintf("home/.aghub/.aghub-stage-%d-3/x", deadPID(t))
	put(left, "x")(s)
	if r := s.exec(goBin, "get", "skills"); r.code != 0 || !s.has(left) {
		t.Errorf("%+v", r)
	}
}

// A kill between creating the folder and making it a junction leaves it empty.
func TestEmptyFolderInTheSlot(t *testing.T) {
	for _, args := range []string{"add skills --from <ROOT>/src/pk", "add skills --name pk"} {
		t.Run(args, func(t *testing.T) {
			fixedDefect(t, all(source, func(s *sandbox) { s.mkdir(s.at("home/.claude/skills/pk")) }), func(s *sandbox, bin string) string {
				if r := s.exec(bin, s.line(args)...); r.code != 0 || !s.has("home/.claude/skills/pk/SKILL.md") {
					return fmt.Sprintf("%+v", r)
				}
				return ""
			})
		})
	}
	t.Run("not empty", func(t *testing.T) {
		s := newSandbox(t, tempBase(t), "g")
		defer s.wipe()
		put("home/.claude/skills/pk/.keep", "")(s)
		if r := s.exec(goBin, line("add skills --name pk")...); r.code != 1 || !s.has("home/.claude/skills/pk/.keep") {
			t.Errorf("%+v", r)
		}
	})
}

func TestCreateOverAnExistingName(t *testing.T) {
	kept := manifest("kept", "author: me")
	fixedDefect(t, put("home/.aghub/kept/SKILL.md", kept), func(s *sandbox, bin string) string {
		r := s.exec(bin, line("add skills --name kept -d other --json")...)
		if s.text("home/.aghub/kept/SKILL.md") != kept {
			return "the old skill was overwritten"
		}
		if r.code != 1 || !strings.Contains(r.stdout+r.stderr, "RESOURCE_EXISTS") {
			return fmt.Sprintf("%+v", r)
		}
		return ""
	})
}
