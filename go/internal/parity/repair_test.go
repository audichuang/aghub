package parity

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// The quarantine directory is named after the moment of the run, in the output
// and in the file tree, which checkWrite cannot normalize: hence this runner
// over the same cases.
var quarantineStamp = regexp.MustCompile(`\d{10}-\d{9}`)

// A Rust panic names the thread id, which differs per process.
var panicThread = regexp.MustCompile(`thread 'main' \(\d+\)`)

func checkRepair(t *testing.T, c skillWriteCase) {
	t.Helper()
	if c.unixOnly && runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	base := tempBase(t)
	type observed struct {
		result
		tree string
	}
	stable := func(s *sandbox, text string) string {
		text = panicThread.ReplaceAllString(s.normalize(text), "thread 'main'")
		return quarantineStamp.ReplaceAllString(skillTempName.ReplaceAllString(text, ".lock.*"), "<STAMP>")
	}
	one := func(name, bin string) (out []observed) {
		s := newSandbox(t, base, name)
		defer s.wipe()
		if c.fixture != nil {
			c.fixture(s)
		}
		for _, st := range c.steps {
			if st.do != nil {
				st.do(s)
				continue
			}
			args := st.argv
			if args == nil {
				args = line(st.args)
			}
			r := s.exec(bin, args...)
			r.stdout, r.stderr = stable(s, r.stdout), stable(s, r.stderr)
			out = append(out, observed{r, stable(s, tree(s))})
		}
		return out
	}
	want := one("o", oracleBin)
	got := one("g", goBin)
	for i, w := range want {
		g := got[i]
		if g.code != w.code {
			t.Fatalf("step %d: exit %d, oracle %d\ngo stderr: %s\noracle stderr: %s", i+1, g.code, w.code, g.stderr, w.stderr)
		}
		if g.stdout != w.stdout {
			t.Errorf("step %d: stdout differs\n--- oracle\n%s--- go\n%s", i+1, w.stdout, g.stdout)
		}
		if g.stderr != w.stderr {
			t.Errorf("step %d: stderr differs\n--- oracle\n%s--- go\n%s", i+1, w.stderr, g.stderr)
		}
		if g.tree != w.tree {
			t.Fatalf("step %d: files differ\n--- oracle\n%s--- go\n%s", i+1, w.tree, g.tree)
		}
	}
}

func repairLock(names ...string) func(*sandbox) {
	var entries []string
	for _, n := range names {
		entries = append(entries, fmt.Sprintf(`%q:{"source":"o/r","sourceType":"github","computedHash":"deadbeef"}`, n))
	}
	return put("proj/skills-lock.json", `{"version":1,"skills":{`+strings.Join(entries, ",")+`}}`)
}

func repairGlobalLock(names ...string) func(*sandbox) {
	return func(s *sandbox) {
		var triples []string
		for _, n := range names {
			triples = append(triples, n, "o/r", "github")
		}
		lockEntries(s, triples...)
	}
}

func skillIn(dir, name string) func(*sandbox) { return put(dir+"/"+name+"/SKILL.md", manifest(name)) }

// preview then commit then a second commit, which must find nothing left.
func previewAndCommit(flags string) []skillStep {
	return []skillStep{
		run(flags + " repair"), run(flags + " repair --json"),
		run(flags + " repair --yes --json"), run(flags + " repair --yes"), run(flags + " repair --json"),
	}
}

func repairCases(t *testing.T, cases []skillWriteCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkRepair(t, c) })
	}
}

func TestRepair(t *testing.T) {
	const (
		slot    = "proj/.agents/skills"
		store   = "proj/.aghub"
		private = "proj/.claude/skills"
		compat  = "proj/.clinerules/skills"
		cline   = "proj/.cline/skills"
	)
	project := func(f ...func(*sandbox)) func(*sandbox) {
		return all(append([]func(*sandbox){inProjectDir, repairLock("demo")}, f...)...)
	}
	legacy := skillIn(slot, "demo")
	master := skillIn(store, "demo")
	fork := put(slot+"/demo/SKILL.md", manifest("demo", "license: npx"))
	cases := []skillWriteCase{
		{name: "legacy project skill", fixture: project(legacy, put(slot+"/demo/scripts/a/run.sh", "x\n")),
			steps: previewAndCommit("-p")},
		{name: "legacy global skill", fixture: all(repairGlobalLock("demo"), skillIn("home/.agents/skills", "demo")),
			steps: previewAndCommit("-g")},
		{name: "named, verbose and alias", fixture: project(legacy, skillIn(slot, "other")), steps: []skillStep{
			run("-p repair demo --json"), run("-p -v migrate demo"), run("-p repair demo -y"), run("-p repair demo"),
			run("-p repair other --yes --json"), run("repair --json"),
		}},
		{name: "nothing to repair", fixture: inProjectDir, steps: []skillStep{
			run("-p repair"), run("-p repair --yes --json"), run("repair --yes"),
		}},
		{name: "unknown name", fixture: project(master), steps: []skillStep{
			run("-p repair nope"), run("-p repair nope --yes --json"), argv("-p", "repair", "", "--json"),
			run("-g repair nope --json"),
		}},
		{name: "locked name with nothing on disk", fixture: all(inProjectDir, repairLock("demo")),
			steps: previewAndCommit("-p")},
		{name: "unlocked copy is not adopted", fixture: all(inProjectDir, legacy), steps: []skillStep{
			run("-p repair demo --json"), run("-p repair demo --yes"),
		}},
		{name: "private copy is never adopted", fixture: project(skillIn(private, "demo")), steps: previewAndCommit("-p")},
		{name: "diverged fork", fixture: project(master, fork), steps: []skillStep{
			run("-p repair"), run("-p repair --yes"), run("-p repair --yes --json"),
		}},
		{name: "identical fork", fixture: project(master, legacy), steps: previewAndCommit("-p")},
		{name: "identical private fork", fixture: project(master, skillIn(private, "demo")), steps: previewAndCommit("-p")},
		{name: "forks in two slots, one diverged", fixture: project(master, legacy, put(private+"/demo/SKILL.md", manifest("demo", "x: y"))),
			steps: previewAndCommit("-p")},
		{name: "master without links", fixture: project(master), steps: previewAndCommit("-p")},
		{name: "unlocked master without links", fixture: all(inProjectDir, master), steps: []skillStep{
			run("-p repair demo --yes --json"),
		}},
		{name: "conformant shared link", fixture: project(master, link(store+"/demo", slot+"/demo")), steps: previewAndCommit("-p")},
		{name: "chain", fixture: project(master, link(store+"/demo", slot+"/demo"), link(slot+"/demo", private+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "chain in the shared slot", fixture: project(master, link(store+"/demo", private+"/demo"), link(private+"/demo", slot+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "global mix", fixture: all(repairGlobalLock("demo", "fork", "gone"),
			skillIn("home/.aghub", "demo"), link("home/.aghub/demo", "home/.claude/skills/demo"), link("home/nowhere", "home/.codex/skills/demo"),
			link("home/.claude/skills/demo", "home/.agents/skills/demo"), skillIn("home/.aghub", "fork"),
			put("home/.cursor/skills/fork/SKILL.md", manifest("fork", "x: y"))), steps: previewAndCommit("-g")},
		{name: "foreign link", fixture: project(master, skillIn("proj/elsewhere", "demo"), link("proj/elsewhere/demo", private+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "foreign link without a skill", fixture: project(master, put("proj/elsewhere/x", ""), link("proj/elsewhere", slot+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "dangling link", fixture: project(master, link("proj/gone", private+"/demo")), steps: previewAndCommit("-p")},
		{name: "circular links", fixture: project(master, link(private+"/demo", slot+"/demo"), link(slot+"/demo", private+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "dangling link and no master", fixture: project(link("proj/gone", private+"/demo")), steps: previewAndCommit("-p")},
		{name: "master is a link", fixture: project(skillIn("proj/elsewhere", "demo"), link("proj/elsewhere/demo", store+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "master is a file", fixture: project(put(store+"/demo", "no")), steps: previewAndCommit("-p")},
		{name: "referrer is a file", fixture: project(put(slot+"/demo", "no")), steps: previewAndCommit("-p")},
		{name: "aliased master", fixture: project(master, link(store, slot)), steps: previewAndCommit("-p")},
		{name: "category directory of the same name", fixture: project(master, link(store+"/demo", private+"/demo"),
			skillIn("proj/.grok/skills/demo", "arxiv")), steps: previewAndCommit("-p")},
		{name: "stale compat link", fixture: project(master, link(store+"/demo", cline+"/demo"), link(store+"/demo", compat+"/demo")),
			steps: previewAndCommit("-p")},
		{name: "compat link is the only way in", fixture: project(master, link(store+"/demo", compat+"/demo")), steps: previewAndCommit("-p")},
		{name: "compat link to a legacy slot", fixture: project(legacy, link(slot+"/demo", compat+"/demo")), steps: previewAndCommit("-p")},
		{name: "compat directory and foreign compat link", fixture: project(master, link(store+"/demo", cline+"/demo"),
			skillIn(compat, "demo"), skillIn("proj/elsewhere", "demo"), link("proj/elsewhere/demo", "proj/.agent/skills/demo")),
			steps: previewAndCommit("-p")},
		{name: "disabled agents", fixture: project(master, put("app/agents.json", `{"disabled":["cline","amp"]}`),
			link("proj/gone", cline+"/demo"), link(store+"/demo", compat+"/demo")), steps: previewAndCommit("-p")},
		{name: "only the shared slot's agents disabled", fixture: project(legacy, put("app/agents.json", `{"enabled":["claude","codex"]}`)),
			steps: previewAndCommit("-p")},
		{name: "corrupt agent settings", fixture: project(master, put("app/agents.json", "{"), link(store+"/demo", cline+"/demo"),
			link(store+"/demo", compat+"/demo")), steps: previewAndCommit("-p")},
		{name: "name that is not a directory name", fixture: all(inProjectDir, repairLock("../../Demo Skill"),
			put(store+"/demo-skill/SKILL.md", manifest("demo")), put(slot+"/demo-skill/SKILL.md", manifest("demo"))),
			steps: previewAndCommit("-p")},
		{name: "unreadable lock", fixture: all(inProjectDir, put("proj/skills-lock.json", "{nope"), legacy), steps: []skillStep{
			run("-p repair"), run("-p repair --yes --json"), run("-p repair demo --json"),
		}},
		{name: "unreadable global lock", fixture: func(s *sandbox) { globalLock(s, "[") }, steps: []skillStep{
			run("repair --json"), run("repair --yes"),
		}},
		{name: "store is a link", fixture: project(legacy, put("proj/away/x", ""), link("proj/away", store)), steps: previewAndCommit("-p")},
		{name: "no lock location", fixture: all(inProjectDir, repairLock("demo"), skillIn(private, "demo"), put("proj/.agents", "")),
			steps: []skillStep{run("-p repair --yes --json"), run("-p repair demo --yes")}},
		// git answers for neither binary: the .git above is not a repository.
		{name: "unanswerable git", fixture: project(legacy, put("proj/.git", "not a gitfile\n")), steps: previewAndCommit("-p")},
	}
	repairCases(t, cases)
}

// Failures after writing has begun. A file where a directory is wanted fails on
// every OS; the second run after clearing it must finish the job.
func TestRepairPartialFailure(t *testing.T) {
	legacy := func(f ...func(*sandbox)) func(*sandbox) {
		base := []func(*sandbox){inProjectDir, repairLock("alpha", "beta", "gamma")}
		for _, n := range []string{"alpha", "beta", "gamma"} {
			base = append(base, skillIn("proj/.agents/skills", n))
		}
		return all(append(base, f...)...)
	}
	resume := func(blocked string) []skillStep {
		return []skillStep{
			run("-p repair --yes --json"), run("-p repair --yes"), remove(blocked),
			run("-p repair --json"), run("-p repair --yes --json"), run("-p repair --yes"),
		}
	}
	repairCases(t, []skillWriteCase{
		{name: "quarantine occupied", fixture: legacy(put("proj/.aghub/.quarantine/beta", "x")), steps: resume("proj/.aghub/.quarantine/beta")},
		{name: "private dir occupied", fixture: legacy(put("proj/.codex/skills", "x")), steps: resume("proj/.codex/skills")},
		{name: "last private dir occupied", fixture: legacy(put("proj/.dsh/skills", "x")), steps: resume("proj/.dsh/skills")},
		{name: "store is a file", fixture: legacy(put("proj/.aghub", "x")), steps: resume("proj/.aghub")},
		{name: "temp link name is a directory", fixture: legacy(put("proj/.agents/skills/.beta.aghub-migrating/x", "x")),
			steps: resume("proj/.agents/skills/.beta.aghub-migrating")},
		{name: "temp link left by a crash", fixture: legacy(link("proj/gone", "proj/.agents/skills/.beta.aghub-migrating")),
			steps: previewAndCommit("-p")},
	})
}

func TestRepairModes(t *testing.T) {
	project := func(f ...func(*sandbox)) func(*sandbox) {
		return all(append([]func(*sandbox){inProjectDir, repairLock("alpha", "beta")}, f...)...)
	}
	legacy := all(skillIn("proj/.agents/skills", "alpha"), skillIn("proj/.agents/skills", "beta"))
	twice := func(restore string) []skillStep {
		return []skillStep{
			run("-p repair --yes --json"), run("-p repair --yes"),
			change(func(s *sandbox) {
				if err := os.Chmod(s.at(restore), 0o755); err != nil {
					s.t.Fatal(err)
				}
			}),
			run("-p repair --yes --json"),
		}
	}
	cases := []skillWriteCase{
		{name: "links inside a legacy skill", fixture: project(legacy, func(s *sandbox) {
			dir := s.at("proj/.agents/skills/alpha")
			s.write(filepath.Join(dir, "node_modules", "m.js"), "x")
			s.write(filepath.Join(dir, ".git", "HEAD"), "ref")
			s.mkdir(filepath.Join(dir, "empty"))
			s.write(filepath.Join(dir, "run.sh"), "x")
			if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
				s.t.Fatal(err)
			}
			s.symlink("run.sh", filepath.Join(dir, "relative"))
			s.symlink("missing/target", filepath.Join(dir, "dangling"))
			s.symlink(s.at("proj/.claude"), filepath.Join(dir, "outside"))
			setXattr(s.t, filepath.Join(dir, "SKILL.md"))
		}), steps: previewAndCommit("-p")},
		{name: "one unreadable skill", fixture: project(legacy, skillReadOnly("proj/.agents/skills/beta", 0)),
			steps: twice("proj/.agents/skills/beta")},
		{name: "unreadable file in a legacy skill", fixture: project(legacy, put("proj/.agents/skills/beta/z", "x"),
			skillReadOnly("proj/.agents/skills/beta/z", 0)), steps: twice("proj/.agents/skills/beta/z")},
		{name: "unreadable fork", fixture: project(skillIn("proj/.aghub", "alpha"), skillIn("proj/.claude/skills", "alpha"),
			put("proj/.claude/skills/alpha/z", "x"), skillReadOnly("proj/.claude/skills/alpha/z", 0)),
			steps: twice("proj/.claude/skills/alpha/z")},
		{name: "unwritable shared slot", fixture: project(legacy, skillReadOnly("proj/.agents/skills", 0o555)),
			steps: twice("proj/.agents/skills")},
		{name: "unwritable quarantine", fixture: project(legacy, put("proj/.aghub/.quarantine/beta/old", "x"),
			skillReadOnly("proj/.aghub/.quarantine/beta", 0o555)), steps: twice("proj/.aghub/.quarantine/beta")},
		{name: "unwritable compat dir", fixture: project(skillIn("proj/.aghub", "alpha"), link("proj/.aghub/alpha", "proj/.cline/skills/alpha"),
			link("proj/.aghub/alpha", "proj/.clinerules/skills/alpha"), skillReadOnly("proj/.clinerules/skills", 0o555)),
			steps: twice("proj/.clinerules/skills")},
		{name: "unreadable compat dir", fixture: project(skillIn("proj/.aghub", "alpha"),
			link("proj/.aghub/alpha", "proj/.clinerules/skills/alpha"), skillReadOnly("proj/.clinerules/skills", 0)),
			steps: twice("proj/.clinerules/skills")},
		{name: "relative chain", fixture: project(skillIn("proj/.aghub", "alpha"), func(s *sandbox) {
			s.symlink("../../.aghub/alpha", s.at("proj/.claude/skills/alpha"))
			s.symlink("../../.claude/skills/alpha", s.at("proj/.agents/skills/alpha"))
		}), steps: previewAndCommit("-p")},
		{name: "git tracked source", fixture: project(legacy, func(s *sandbox) {
			addGit(s)
			git := func(args ...string) {
				cmd := exec.Command("git", append([]string{"-C", s.Project}, args...)...)
				cmd.Env = []string{"HOME=" + s.Home, "PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"),
					"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}
				if out, err := cmd.CombinedOutput(); err != nil {
					s.t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			// Under bin/, which tree() skips: an index differs from run to run.
			git("init", "-q", "--separate-git-dir", s.at("bin/repo.git"))
			git("add", "--", ".agents/skills/alpha/SKILL.md")
		}), steps: previewAndCommit("-p")},
	}
	// The others take access away with mode bits.
	portable := []string{"links inside a legacy skill", "relative chain", "git tracked source"}
	for i := range cases {
		cases[i].unixOnly = !slices.Contains(portable, cases[i].name)
	}
	repairCases(t, cases)
}

// Each command waits out the full lock timeout in both binaries.
func TestRepairLockHeld(t *testing.T) {
	var held *lock.Guard
	release := change(func(*sandbox) { held.Release() })
	repairCases(t, []skillWriteCase{
		{name: "project", fixture: all(inProjectDir, repairLock("demo"), skillIn("proj/.agents/skills", "demo")), steps: []skillStep{
			hold(true, &held), run("-p repair --yes --json"), run("-p repair --json"), release,
		}},
	})
}
