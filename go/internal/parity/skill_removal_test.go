package parity

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// held is one Master granted to claude and cursor, plus a neighbour.
func held(s *sandbox) {
	put("home/.aghub/a/SKILL.md", manifest("a"))(s)
	put("home/.aghub/b/SKILL.md", manifest("b"))(s)
	link("home/.aghub/a", "home/.claude/skills/a")(s)
	link("home/.aghub/a", "home/.cursor/skills/a")(s)
	link("home/.aghub/b", "home/.claude/skills/b")(s)
	lockEntries(s, "a", "o/r", "github", "b", "o/r", "github", "gone", "o/r", "github")
}

func onlyClaude(s *sandbox) {
	put("home/.aghub/a/SKILL.md", manifest("a"))(s)
	link("home/.aghub/a", "home/.claude/skills/a")(s)
	lockEntries(s, "a", "o/r", "github", "gone", "o/r", "github")
}

func projectGit(tracked bool) func(*sandbox) {
	return func(s *sandbox) {
		inProjectDir(s)
		put("proj/.agents/skills/s/SKILL.md", manifest("s"))(s)
		git := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", s.Project}, args...)...)
			cmd.Env = append(os.Environ(), "HOME="+s.Home, "USERPROFILE="+s.Home, "XDG_CONFIG_HOME="+s.Home,
				"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				s.t.Skipf("git: %v %s", err, out)
			}
		}
		// Outside what the tree compares: an index records inodes and times.
		git("init", "-q", "--template=", "--separate-git-dir="+filepath.Join(s.Root, "bin", "repo.git"))
		if tracked {
			git("add", ".agents")
		}
	}
}

// every is the same delete previewed, previewed as text, committed and repeated.
func every(args string) []skillStep {
	return []skillStep{
		run(args + " --json"),
		run(args),
		run("-v " + args + " --yes --dry-run"),
		run("-v " + args + " --yes --json"),
		run(args + " --yes"),
		run(args + " --yes --json"),
		run(args),
	}
}

// fileLink is what os.Symlink makes: on Windows a file link when the target does
// not exist yet, which leads nowhere even once it is a folder.
func fileLink(target, at string) func(*sandbox) {
	return func(s *sandbox) { s.symlink(s.at(target), s.at(at)) }
}

// whileOpen runs steps with a handle on rel. Windows can then neither delete the
// file nor rename over it; elsewhere the steps simply succeed, in both builds.
func whileOpen(rel string, steps ...skillStep) []skillStep { return holding(rel, false, steps) }

// whileUnreadable also keeps Windows from reading rel.
func whileUnreadable(rel string, steps ...skillStep) []skillStep { return holding(rel, true, steps) }

func holding(rel string, exclusive bool, steps []skillStep) []skillStep {
	var handle io.Closer
	var before []byte
	open := change(func(s *sandbox) {
		var err error
		if before, err = os.ReadFile(s.at(rel)); err != nil {
			s.t.Fatal(err)
		}
		if handle, err = holdFile(s.at(rel), exclusive); err != nil {
			s.t.Fatal(err)
		}
		s.t.Cleanup(func() { handle.Close() })
	})
	// Closed before the Windows profile is wiped for the next binary.
	closed := change(func(s *sandbox) {
		handle.Close()
		now, err := os.ReadFile(s.at(rel))
		if runtime.GOOS == "windows" && (err != nil || !bytes.Equal(now, before)) {
			s.t.Fatalf("%s changed under the handle, so no failure was provoked: %v", rel, err)
		}
	})
	return append(append([]skillStep{open}, steps...), closed)
}

func TestSkillRemovals(t *testing.T) {
	broken := "<<<<<<< HEAD\n"
	cases := []skillWriteCase{
		{name: "sole holder", fixture: onlyClaude, steps: every("delete skills a")},
		{name: "sole holder committed first", fixture: onlyClaude, steps: []skillStep{run("delete skills a -y")}},
		{name: "shared master", fixture: held, steps: every("delete skills a")},
		{name: "shared master all agents", fixture: held, steps: every("delete skills a --all-agents")},
		{name: "whole list", fixture: held, steps: every("-a claude,cursor delete skills a")},
		{name: "partial list", fixture: held, steps: every("-a claude delete skills a")},
		{name: "list with a stranger", fixture: held, steps: every("-a claude,codex delete skills a")},
		{name: "repeated list", fixture: held, steps: every("-a claude,claude delete skills a")},
		{name: "list all agents", fixture: held, steps: every("-a cursor,codex delete skills a --all-agents")},
		{name: "absent", fixture: held, steps: every("delete skills nothing")},
		{name: "absent list", fixture: held, steps: every("-a claude,cursor delete skills nothing")},
		{name: "lock only", fixture: held, steps: every("delete skills gone")},
		{name: "lock only all agents", fixture: held, steps: every("delete skills gone --all-agents")},
		{name: "orphan master", fixture: put("home/.aghub/a/SKILL.md", manifest("a")), steps: every("delete skills a --all-agents")},
		{name: "orphan master without all", fixture: put("home/.aghub/a/SKILL.md", manifest("a")), steps: every("delete skills a")},
		{name: "two masters of one name", fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")), put("home/.aghub/c/SKILL.md", manifest("a"))),
			steps: []skillStep{run("delete skills a --all-agents -y --json"), run("delete skills a --all-agents")}},
		{name: "disabled holder", fixture: all(held, settings(`{"disabled":["cursor"]}`)), steps: append(every("delete skills a --all-agents"),
			every("-a claude,cursor delete skills a")...)},
		{name: "disabled beside the request", fixture: all(held, settings(`{"disabled":["cursor"]}`)), steps: every("delete skills a")},
		{name: "unreadable settings", fixture: all(onlyClaude, settings("{")), steps: every("delete skills a")},
		{name: "unreadable settings with a list", fixture: all(held, settings("{")), steps: append(append(every("-a claude,cursor delete skills a"),
			every("-a claude delete skills b")...), every("delete skills a --all-agents")...)},
		{name: "unreadable settings and a refused commit", fixture: all(projectGit(true), settings("{")),
			steps: every("-p -a codex delete skills s --all-agents")},
		{name: "private copy", fixture: put("home/.claude/skills/old/SKILL.md", manifest("old")), steps: every("delete skills old")},
		{name: "private copy all agents", fixture: put("home/.claude/skills/old/SKILL.md", manifest("old")),
			steps: every("delete skills old --all-agents")},
		{name: "grouped folder", fixture: put("home/.claude/skills/group/deep/SKILL.md", manifest("nested")), steps: every("delete skills nested")},
		{name: "renamed folder", fixture: put("home/.claude/skills/Other/SKILL.md", manifest("real")), steps: every("delete skills real")},
		{name: "shared slot", fixture: put("home/.agents/skills/s/SKILL.md", manifest("s")), steps: append(every("-a codex delete skills s"),
			every("-a codex delete skills s --all-agents")...)},
		{name: "shared slot linked", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")), link("home/.aghub/s", "home/.agents/skills/s"),
			link("home/.aghub/s", "home/.claude/skills/s")), steps: append(append(every("-a codex delete skills s"),
			every("delete skills s")...), every("-a codex delete skills s")...)},
		{name: "forked copy", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")), put("home/.agents/skills/s/SKILL.md", manifest("s", "fork: 1")),
			link("home/.aghub/s", "home/.claude/skills/s")), steps: append(every("delete skills s"), every("delete skills s --all-agents")...)},
		{name: "forked copy under another folder", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")),
			put("home/.agents/skills/t/SKILL.md", manifest("s")), link("home/.aghub/s", "home/.claude/skills/s")),
			steps: every("delete skills s")},
		{name: "aliased master", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")), link("home/.aghub", "home/.agents/skills")),
			steps: append(every("-a codex delete skills s"), every("delete skills s --all-agents")...)},
		{name: "link chain", fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")), link("home/.aghub/a", "home/.agents/skills/a"),
			link("home/.agents/skills/a", "home/.claude/skills/a")), steps: append(append(every("-a codex delete skills a"),
			every("delete skills a")...), every("-a codex delete skills a")...)},
		{name: "link to a private copy", fixture: all(put("home/.claude/skills/p/SKILL.md", manifest("p")),
			link("home/.claude/skills/p", "home/.cursor/skills/p")), steps: append(append(every("delete skills p"),
			every("-a cursor delete skills p")...), every("-a claude,cursor delete skills p")...)},
		{name: "dangling link", fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")), link("home/.aghub/a", "home/.claude/skills/a"),
			link("home/.aghub/a", "home/.cursor/skills/a"), func(s *sandbox) { s.mkdir(s.at("gone")); link("gone", "home/.codex/skills/a")(s) }),
			steps: every("delete skills a --all-agents")},
		{name: "master outside the roots", fixture: all(put("other/a/SKILL.md", manifest("a")), link("other/a", "home/.claude/skills/a")),
			steps: append(every("delete skills a"), every("delete skills a --all-agents")...)},
		{name: "broken lock", fixture: all(onlyClaude, func(s *sandbox) { globalLock(s, broken) }), steps: every("delete skills a")},
		{name: "broken lock lock only", fixture: func(s *sandbox) { globalLock(s, broken) }, steps: every("delete skills gone")},
		{name: "broken config in the list", fixture: all(held, put("home/.cursor/mcp.json", "{")), steps: every("-a claude,cursor delete skills a")},
		{name: "broken config alone", fixture: all(held, put("home/.cursor/mcp.json", "{")), steps: every("delete skills a")},
		{name: "unlisted agent refuses", fixture: held, steps: []skillStep{
			run("-a claude,bogus delete skills a --json"), run("-a all delete skills a --json"), run("-p delete skills a --json")}},
		{name: "unreadable holder", fixture: all(held, func(s *sandbox) { s.mkdir(s.at("home/.kiro/skills")) },
			skillReadOnly("home/.kiro/skills", 0o000)), steps: append(every("-a claude,cursor delete skills a"),
			every("delete skills a --all-agents")...)},
		// The failures after the first destructive step.
		{name: "master cannot go", fixture: all(onlyClaude, skillReadOnly("home/.aghub", 0o555)), steps: []skillStep{
			run("delete skills a --yes --json"),
			change(skillReadOnly("home/.aghub", 0o755)),
			run("delete skills a --all-agents --yes"),
		}},
		{name: "master cannot go from a list", fixture: all(held, skillReadOnly("home/.aghub", 0o555)), steps: []skillStep{
			run("-a claude,cursor delete skills a --yes --json"),
			change(skillReadOnly("home/.aghub", 0o755)),
		}},
		{name: "master cannot go in text", fixture: all(onlyClaude, skillReadOnly("home/.aghub", 0o555)), steps: []skillStep{
			run("delete skills a --yes"),
			change(skillReadOnly("home/.aghub", 0o755)),
		}},
		{name: "link cannot go", fixture: all(held, skillReadOnly("home/.cursor/skills", 0o555)), steps: []skillStep{
			run("delete skills a --all-agents --yes --json"),
			run("-a claude,cursor delete skills a --yes"),
			change(skillReadOnly("home/.cursor/skills", 0o755)),
		}},
		{name: "master half readable", fixture: all(onlyClaude, put("home/.aghub/a/sub/f", "x"), skillReadOnly("home/.aghub/a/sub", 0o555)),
			steps: []skillStep{run("delete skills a --yes --json"), change(skillReadOnly("home/.aghub/a/sub", 0o755))}},
		{name: "lock cannot be written", fixture: all(onlyClaude, skillReadOnly("state/skills", 0o555)), steps: []skillStep{
			run("delete skills a --yes --json"),
			change(skillReadOnly("state/skills", 0o755)),
		}},
		{name: "lock cannot be written in text", fixture: all(held, skillReadOnly("state/skills", 0o555)), steps: []skillStep{
			run("delete skills a --all-agents --yes"),
			change(skillReadOnly("state/skills", 0o755)),
		}},

		// The same failures on Windows, which has no mode bits to provoke them with.
		{name: "master file held open", fixture: onlyClaude, steps: whileOpen("home/.aghub/a/SKILL.md",
			run("delete skills a --yes --json"), run("delete skills a --all-agents --yes"))},
		{name: "master file held open from a list", fixture: held, steps: whileOpen("home/.aghub/a/SKILL.md",
			run("-a claude,cursor delete skills a --yes --json"))},
		{name: "master half held open", fixture: all(onlyClaude, put("home/.aghub/a/sub/f", "x")), steps: append(whileOpen("home/.aghub/a/sub/f",
			run("delete skills a --yes --json")), run("delete skills a --all-agents --yes --json"))},
		{name: "lock held open", fixture: onlyClaude, steps: whileOpen("state/skills/.skill-lock.json", run("delete skills a --yes --json"))},
		{name: "lock held open in text", fixture: held, steps: whileOpen("state/skills/.skill-lock.json",
			run("delete skills a --all-agents --yes"))},

		{name: "lock held unreadable", fixture: onlyClaude, steps: whileUnreadable("state/skills/.skill-lock.json",
			run("prune-lock --json"), run("prune-lock --yes --json"), run("-v prune-lock --yes"),
			run("delete skills a --json"), run("delete skills a --yes --json"))},
		{name: "lock held unreadable in text", fixture: held, steps: whileUnreadable("state/skills/.skill-lock.json",
			run("-a claude,cursor delete skills a --yes"), run("delete skills a --all-agents --yes"))},
		{name: "project lock held unreadable", fixture: all(inProjectDir, put("proj/.aghub/a/SKILL.md", manifest("a")),
			link("proj/.aghub/a", "proj/.claude/skills/a"), put("proj/skills-lock.json", `{"version":1,"skills":{}}`)),
			steps: whileUnreadable("proj/skills-lock.json", run("-p prune-lock --yes --json"), run("-p delete skills a --yes --json"))},
		{name: "manifest held unreadable", fixture: held, steps: whileUnreadable("home/.aghub/a/SKILL.md",
			run("-v -a all get skills --json"), run("doctor --verify-links --json"), run("delete skills a --yes --json"),
			run("delete skills a --all-agents --yes --json"), run("prune-lock --yes --json"))},

		{name: "a skills folder behind a mistyped link", fixture: all(fileLink("home/.claude/skills", "home/.windsurf/skills"), held),
			steps: append([]skillStep{run("-v -a windsurf get skills --json"), run("-v -a all get skills"), run("doctor --verify-links --json"),
				run("skill-usage -v")}, append(every("delete skills a"), every("delete skills a --all-agents")...)...)},
		// Both shapes of a skills folder that leads to itself; on Windows the file
		// link holds nothing and the directory one cannot be read.
		{name: "a holder behind a looped file link", fixture: all(held, fileLink("home/.windsurf/skills", "home/.windsurf/skills")),
			steps: append([]skillStep{run("-v -a all get skills --json")}, every("delete skills a --all-agents")...)},
		{name: "a holder behind a looped folder link", fixture: all(held, link("home/.windsurf/skills", "home/.windsurf/skills")),
			steps: append([]skillStep{run("-v -a all get skills --json")}, every("delete skills a --all-agents")...)},
		{name: "a holder's link through a file", fixture: all(onlyClaude, put("home/file", "f"),
			put("home/.claude/skills/healthy/SKILL.md", manifest("healthy")), link("home/file/y", "home/.claude/skills/healthy/broken")),
			steps: append([]skillStep{run("-v get skills --json"), run("doctor --verify-links --json")},
				append(every("delete skills a"), every("delete skills a --all-agents")...)...)},

		{name: "project", fixture: all(inProjectDir, put("proj/.aghub/a/SKILL.md", manifest("a")), link("proj/.aghub/a", "proj/.claude/skills/a"),
			put("proj/skills-lock.json", `{"version":1,"skills":{"a":{"source":"o/r","sourceType":"github","computedHash":"x"},"gone":{"source":"o/r","sourceType":"github","computedHash":"y"}}}`)),
			steps: every("-p delete skills a")},
		{name: "project copy tracked by git", fixture: projectGit(true), steps: append(every("-p -a codex delete skills s"),
			every("-p -a codex delete skills s --all-agents")...)},
		{name: "project copy untracked", fixture: projectGit(false), steps: every("-p -a codex delete skills s --all-agents")},
		{name: "project copy in a broken repository", fixture: all(inProjectDir, put("proj/.agents/skills/s/SKILL.md", manifest("s")),
			put("proj/.git", "not a gitfile\n")), steps: every("-p -a codex delete skills s --all-agents")},

		{name: "prune lock", fixture: held, steps: []skillStep{
			run("prune-lock --json"), run("prune-lock"), run("-v prune-lock --yes --dry-run"), run("-v prune-lock --yes"),
			run("prune-lock --yes --json"), run("prune-lock -y"),
		}},
		{name: "prune lock scopes", fixture: all(held, inProjectDir,
			put("proj/skills-lock.json", `{"version":1,"skills":{"gone":{"source":"o/r","sourceType":"github","computedHash":"y"}}}`)), steps: []skillStep{
			run("prune-lock -p --json"), run("prune-lock --all --json"), run("-v prune-lock --all --yes"), run("prune-lock -p --yes --json"),
		}},
		{name: "prune lock outside a project", fixture: held, steps: []skillStep{
			run("prune-lock -p --json"), run("-v prune-lock --all --json"), run("-v prune-lock --all --yes --json"),
		}},
		{name: "prune lock with the project lock held open", fixture: all(held, inProjectDir,
			put("proj/skills-lock.json", `{"version":1,"skills":{"gone":{"source":"o/r","sourceType":"github","computedHash":"y"}}}`)),
			steps: whileOpen("proj/skills-lock.json", run("prune-lock --all --yes --json"))},
		{name: "prune lock empty", steps: []skillStep{run("prune-lock --json"), run("prune-lock --yes"), run("prune-lock -y --json")}},
		{name: "prune lock broken", fixture: func(s *sandbox) { globalLock(s, broken) }, steps: []skillStep{
			run("prune-lock --json"), run("prune-lock --yes --json"), run("-v prune-lock --yes"),
		}},
		{name: "prune lock broken project", fixture: all(held, inProjectDir, put("proj/skills-lock.json", broken)), steps: []skillStep{
			run("prune-lock --all --yes --json"), run("prune-lock --all"), run("prune-lock -p --yes"),
		}},
		{name: "prune lock unreadable disk", fixture: all(held, skillReadOnly("home/.cursor/skills", 0o000)), steps: []skillStep{
			run("prune-lock --json"), run("prune-lock --yes --json"), run("delete skills b --yes --json"),
			change(skillReadOnly("home/.cursor/skills", 0o755)),
		}},
		// Unix stops the prune at a folder below a file; Windows calls it not found.
		{name: "prune lock with a file for an agent folder", fixture: all(onlyClaude, put("home/.cursor", "not a directory")), steps: []skillStep{
			run("prune-lock --json"), run("prune-lock --yes"), run("prune-lock --yes --json"),
		}},
		// The lock read after the files are already gone must still word the refusal.
		{name: "prune lock unreadable lock", fixture: all(onlyClaude, skillReadOnly("state/skills/.skill-lock.json", 0o000)), steps: []skillStep{
			run("prune-lock --json"), run("prune-lock --yes --json"), run("-v prune-lock --yes"),
			run("delete skills a --json"), run("delete skills a --yes --json"),
		}},
		{name: "unreadable lock in text", fixture: all(onlyClaude, skillReadOnly("state/skills/.skill-lock.json", 0o000)), steps: []skillStep{
			run("delete skills a --all-agents --yes"),
		}},
		{name: "unreadable lock with a list", fixture: all(held, skillReadOnly("state/skills/.skill-lock.json", 0o000)), steps: []skillStep{
			run("-a claude,cursor delete skills a --yes --json"),
		}},
		{name: "lock is a directory", fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")), link("home/.aghub/a", "home/.claude/skills/a"),
			func(s *sandbox) { s.mkdir(s.at("state/skills/.skill-lock.json")) }), steps: []skillStep{
			run("prune-lock --yes --json"), run("prune-lock --yes"), run("delete skills a --yes --json"),
		}},
		{name: "unreadable project lock", fixture: all(inProjectDir, put("proj/.aghub/a/SKILL.md", manifest("a")),
			link("proj/.aghub/a", "proj/.claude/skills/a"), put("proj/skills-lock.json", `{"version":1,"skills":{}}`),
			skillReadOnly("proj/skills-lock.json", 0o000)), steps: []skillStep{
			run("-p prune-lock --yes --json"), run("-p delete skills a --yes --json"),
		}},
		{name: "prune lock cannot write the project", fixture: all(held, inProjectDir,
			put("proj/skills-lock.json", `{"version":1,"skills":{"gone":{"source":"o/r","sourceType":"github","computedHash":"y"}}}`),
			skillReadOnly("proj", 0o555)), steps: []skillStep{
			run("prune-lock --all --yes --json"),
			change(skillReadOnly("proj", 0o755)),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// coincide is a project whose codex and opencode link one Master, with linking
// making windsurf's skills folder lead to claude's, which does not exist yet.
func coincide(linking func(target, at string) func(*sandbox)) func(*sandbox) {
	return all(inProjectDir, put("proj/.aghub/a/SKILL.md", manifest("a")), link("proj/.aghub/a", "proj/.codex/skills/a"),
		link("proj/.aghub/a", "proj/.opencode/skills/a"), linking("proj/.claude/skills", "proj/.windsurf/skills"))
}

func TestSkillMoves(t *testing.T) {
	alone := all(put("home/.aghub/a/SKILL.md", manifest("a")), link("home/.aghub/a", "home/.claude/skills/a"),
		lockFor("a", "o/r", "github", "u"))
	transfer := func(args string) []skillStep {
		return []skillStep{
			run("-v transfer skill " + args + " --json"),
			run("transfer skill " + args),
		}
	}
	reconcile := func(args string) []skillStep {
		return []skillStep{
			run("reconcile skill " + args + " --json"),
			run("reconcile skill " + args),
			run("-v reconcile skill " + args + " --yes --dry-run"),
			run("-v reconcile skill " + args + " --yes --json"),
			run("reconcile skill " + args + " --yes"),
		}
	}
	const from = "--from-agent claude --name a "
	cases := []skillWriteCase{
		{name: "transfer", fixture: alone, steps: transfer(from + "--to cursor --to codex --to cursor")},
		{name: "transfer to itself", fixture: alone, steps: transfer(from + "--to claude")},
		{name: "transfer unsupported", fixture: alone, steps: transfer(from + "--to cursor zed")},
		{name: "transfer missing", fixture: alone, steps: transfer("--from-agent claude --name no --to cursor")},
		{name: "transfer onto a folder", fixture: all(alone, put("home/.cursor/skills/a/notes", "mine")), steps: transfer(from + "--to cursor codex")},
		{name: "transfer onto another skill", fixture: all(alone, put("home/.cursor/skills/x/SKILL.md", manifest("a", "mine: 1"))),
			steps: transfer(from + "--to cursor")},
		{name: "transfer a private copy", fixture: put("home/.claude/skills/a/SKILL.md", manifest("a")), steps: transfer(from + "--to cursor codex")},
		{name: "transfer a copy beside a different master", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")),
			put("home/.aghub/a/SKILL.md", manifest("a", "other: 1"))), steps: transfer(from + "--to cursor")},
		{name: "transfer a folder of another name", fixture: put("home/.claude/skills/Other/SKILL.md", manifest("a")),
			steps: transfer(from + "--to cursor")},
		{name: "transfer in a project", fixture: all(inProjectDir, put("proj/.claude/skills/a/SKILL.md", manifest("a"))), steps: []skillStep{
			run("-p transfer skill " + from + "--to cursor codex --json"),
			run("-p transfer skill " + from + "--to gemini"),
		}},
		{name: "transfer outside a project", fixture: alone, steps: []skillStep{run("-p transfer skill " + from + "--to cursor --json")}},

		{name: "add only", fixture: alone, steps: reconcile(from + "--add cursor,codex")},
		{name: "move", fixture: alone, steps: reconcile(from + "--add cursor --remove claude")},
		{name: "drop one of two", fixture: held, steps: reconcile(from + "--remove cursor")},
		{name: "drop both", fixture: held, steps: reconcile(from + "--remove cursor,claude")},
		{name: "drop the source keeping another", fixture: held, steps: reconcile(from + "--remove claude")},
		{name: "drop twice", fixture: held, steps: reconcile(from + "--remove cursor --remove cursor")},
		{name: "drop an absent one", fixture: held, steps: reconcile(from + "--remove codex")},
		{name: "add and remove one", fixture: held, steps: reconcile(from + "--add codex --remove codex")},
		{name: "source already dropped", fixture: held, steps: append(reconcile("--from-agent codex --name a --remove cursor"),
			reconcile("--from-agent codex --name a --add gemini")...)},
		{name: "source dropped, holders off", fixture: all(held, settings(`{"disabled":["claude","cursor"]}`)),
			steps: reconcile("--from-agent codex --name a --add gemini")},
		{name: "nothing holds it", fixture: held, steps: reconcile("--from-agent claude --name no --remove cursor")},
		{name: "drop a reader of the shared slot", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")),
			link("home/.aghub/s", "home/.agents/skills/s"), link("home/.aghub/s", "home/.claude/skills/s")),
			steps: reconcile("--from-agent claude --name s --remove codex")},
		{name: "move out of the shared slot", fixture: put("home/.agents/skills/s/SKILL.md", manifest("s")),
			steps: reconcile("--from-agent codex --name s --add claude --remove codex")},
		{name: "add beside the shared slot and remove", fixture: all(put("home/.aghub/s/SKILL.md", manifest("s")),
			link("home/.aghub/s", "home/.agents/skills/s")), steps: reconcile("--from-agent codex --name s --add cursor --remove codex")},
		{name: "move onto a different master", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")),
			put("home/.aghub/a/SKILL.md", manifest("a", "other: 1"))), steps: reconcile(from + "--add cursor --remove claude")},
		{name: "move a skill holding a link", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")), put("other/f", "x"),
			link("other", "home/.claude/skills/a/ref"), put("home/.aghub/a/SKILL.md", manifest("a"))),
			steps: reconcile(from + "--add cursor --remove claude")},
		{name: "a copy fails", fixture: all(held, put("home/.gemini/skills/a/notes", "mine")), steps: reconcile(from + "--add gemini --remove cursor")},
		{name: "unsupported target", fixture: alone, steps: reconcile(from + "--add zed --remove claude")},
		{name: "move cannot take the master", fixture: all(held, skillReadOnly("home/.cursor/skills", 0o555)), steps: []skillStep{
			run("reconcile skill " + from + "--remove claude,cursor --yes --json"),
			change(skillReadOnly("home/.cursor/skills", 0o755)),
		}},

		// The reconcile_skill and transfer_skill unit tests of transfer.rs.
		{name: "never a holder with a lock entry", fixture: all(alone, put("home/.cursor/mcp.json", "{}")),
			steps: reconcile(from + "--remove cursor,codex")},
		{name: "drop the stale source and another", fixture: held, steps: reconcile("--from-agent codex --name a --remove codex,cursor")},
		{name: "drop one of three", fixture: all(held, link("home/.aghub/a", "home/.kiro/skills/a")),
			steps: reconcile("--from-agent codex --name a --remove cursor,claude")},
		{name: "rows keep the request order", fixture: all(held, link("home/.aghub/a", "home/.agents/skills/a")),
			steps: reconcile(from + "--remove claude,codex,cursor")},
		{name: "add two sharing a dir", fixture: alone, steps: reconcile(from + "--add codex,warp,amp")},
		{name: "drop a private copy while adding", fixture: put("home/.claude/skills/a/SKILL.md", manifest("a")),
			steps: reconcile(from + "--add codex --remove claude")},
		{name: "unreadable holder blocks the master", fixture: all(held, func(s *sandbox) { s.mkdir(s.at("home/.kiro/skills")) },
			skillReadOnly("home/.kiro/skills", 0o000)), steps: append(append(reconcile(from+"--remove claude,cursor"),
			reconcile(from+"--remove claude,cursor,kiro")...), reconcile(from+"--add codex --remove claude")...)},
		{name: "link that cannot be unlinked", fixture: all(held, link("home/.aghub/a", "home/.kiro/skills/a"),
			skillReadOnly("home/.cursor/skills", 0o555)), steps: []skillStep{
			run("reconcile skill " + from + "--remove claude,cursor,kiro --yes --json"),
			run("reconcile skill " + from + "--remove claude,cursor,kiro --yes"),
			change(skillReadOnly("home/.cursor/skills", 0o755)),
		}},
		{name: "regrant keeps the owner", fixture: all(alone, lockFor("a", "o/r", "github", "https://github.com/o/r.git")),
			steps: transfer(from + "--to cursor codex")},
		{name: "regrant leaves a url less owner", fixture: all(alone, lockFor("a", "o/r", "github", "")), steps: transfer(from + "--to cursor")},
		{name: "regrant keeps an untracked master", fixture: all(put("home/.aghub/a/SKILL.md", manifest("a")),
			link("home/.aghub/a", "home/.claude/skills/a")), steps: transfer(from + "--to cursor codex")},
		{name: "grant a folder with a python cache", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")),
			put("home/.claude/skills/a/__pycache__/x.pyc", "x")), steps: transfer(from + "--to cursor codex")},
		{name: "owned by another source", fixture: all(put("home/.claude/skills/a/SKILL.md", manifest("a")),
			lockFor("a", "o/r", "github", "https://token@github.com/o/r.git")), steps: append(transfer(from+"--to cursor"),
			reconcile(from+"--add codex --remove claude")...)},
		{name: "transfer with a broken lock", fixture: all(alone, func(s *sandbox) { globalLock(s, "<<<<<<< HEAD\n") }),
			steps: transfer(from + "--to cursor")},

		{name: "move with unreadable settings", fixture: all(held, settings("{")), steps: append(append(reconcile(from+"--remove cursor"),
			reconcile(from+"--add codex --remove claude,cursor")...), reconcile("--from-agent gemini --name a --add kiro")...)},

		// windsurf's folder is claude's, which only the copy creates. The second
		// is what Go's os.Symlink makes of that on Windows: a file link, which
		// leads nowhere even once the folder exists.
		{name: "a copy makes a later delete coincide", fixture: coincide(link), steps: reconcile(
			"-p --from-agent codex --name a --add claude --remove opencode,windsurf")},
		{name: "a copy behind a mistyped link", fixture: coincide(fileLink), steps: reconcile("-p --from-agent codex --name a --add claude --remove opencode,windsurf")},

		{name: "add to a list", fixture: source, steps: []skillStep{
			run("-a claude,cursor add skills --name n --json"),
			run("-a claude,cursor add skills --name n"),
			run("-v -a codex,gemini add skills --from <ROOT>/src/pk"),
			run("-a claude,zed add skills --name z --json"),
			run("-a claude,cursor add skills --json"),
			run("-a claude, add skills --name one"),
		}},
		{name: "add to a list partly", fixture: all(source, put("home/.cursor/skills/pk/notes", "mine")), steps: []skillStep{
			run("-a claude,cursor add skills --from <ROOT>/src/pk --json"),
			run("-a claude,cursor add skills --from <ROOT>/src/pk"),
		}},
		{name: "update a list", fixture: held, steps: []skillStep{
			run("-a claude,cursor update skills a -d x --json"),
			run("-v -a claude,cursor update skills a -d y"),
			run("-a claude,codex update skills a -d z --json"),
			run("-a claude,codex update skills a -d z"),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}
