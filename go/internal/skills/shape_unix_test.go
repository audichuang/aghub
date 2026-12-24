//go:build !windows

// Ports of the unit tests of skills/path_identity.rs and skills/shape.rs that
// skills_test.go and repair_unix_test.go do not hold. Subtests are named after
// the Rust test.

package skills

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

func TestBothQueriesResolveEverySpelling(t *testing.T) {
	root := tempDir(t)
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(real, "inner"), filepath.Join(real, "ref"))
	link(t, real, filepath.Join(root, "alias"))
	link(t, filepath.Join(real, "inner"), filepath.Join(root, "link"))
	// Concatenated: filepath.Join would clean the spelling under test away.
	for _, c := range []struct{ input, entry, resolved string }{
		{real + "/inner/..", real, real},
		{root + "/link/..", real, real},
		{root + "/alias/missing/leaf", real + "/missing/leaf", real + "/missing/leaf"},
		{root + "/alias/ref", real + "/ref", real + "/inner"},
		{root + "/alias/ref/", real + "/ref", real + "/inner"},
	} {
		if got := entryIdentity(c.input); got != c.entry {
			t.Errorf("entryIdentity(%s) = %s, want %s", c.input, got, c.entry)
		}
		if got := paths.ResolveExisting(c.input); got != c.resolved {
			t.Errorf("ResolveExisting(%s) = %s, want %s", c.input, got, c.resolved)
		}
	}
}

// denyAccess takes every permission off path until the test ends, and skips the
// test where that denies nothing.
func denyAccess(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores mode bits")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o755) })
}

func TestShapeOfAnUnreadableDirectoryIsAFork(t *testing.T) {
	root := tempDir(t)
	master := writeSkill(t, filepath.Join(root, ".aghub", "foo"), "foo")
	fork := writeSkill(t, filepath.Join(root, ".claude", "skills", "foo"), "foo")
	denyAccess(t, fork)
	if got, _ := ClassifyShape(fork, master); got != ShapeForkedCopy {
		t.Errorf("shape = %d: an undecidable probe must never read as a foreign directory", got)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (p repairPlan) refusals() []refuseKind {
	var out []refuseKind
	for _, r := range p.rows {
		if r.action == actRefuse {
			out = append(out, r.refuse)
		}
	}
	return out
}

// noop: nothing to write and nothing to decide.
func (p repairPlan) noop() bool {
	return !slices.ContainsFunc(p.rows, func(r plannedReferrer) bool {
		return r.action != actLeave && r.action != actLeaveForeign
	})
}

func TestPlanRepair(t *testing.T) {
	const locked, unlocked = true, false
	type rows map[string]repairAction
	master := func(w repairWorld) { w.skill(".aghub", "demo", "master") }
	legacy := func(w repairWorld) { w.skill(".agents/skills", "demo", "legacy") }
	private := func(w repairWorld) { w.skill(".claude/skills", "demo", "hand-placed") }
	broken := func(w repairWorld) { w.link("nowhere", claudeDemo) }
	for _, c := range []struct {
		name   string
		setup  []func(w repairWorld)
		inLock bool
		grant  []model.AgentType
		want   rows
		// refuse is the one reason every refusal has; nil for no refusal.
		refuse  []refuseKind
		adopts  string
		noop    bool
		tracked []string
	}{
		{name: "a_lock_named_shared_slot_is_adopted_as_the_master", setup: []func(repairWorld){legacy}, inLock: locked,
			want: rows{sharedDemo: actAdopt}, adopts: sharedDemo},
		{name: "a_git_tracked_shared_slot_refuses_instead_of_migrating", setup: []func(repairWorld){legacy, func(w repairWorld) {
			runGit(w.t, w.root, "init", "-q")
			runGit(w.t, w.root, "add", "--", sharedDemo+"/SKILL.md")
		}}, inLock: locked, want: rows{sharedDemo: actRefuse}, refuse: []refuseKind{refuseGitTracked}, tracked: []string{sharedDemo}},
		{name: "an_untracked_shared_slot_inside_a_repo_still_migrates", setup: []func(repairWorld){legacy, func(w repairWorld) {
			runGit(w.t, w.root, "init", "-q")
		}}, inLock: locked, want: rows{sharedDemo: actAdopt}, adopts: sharedDemo},
		{name: "a_git_tracked_fork_is_not_quarantined", setup: []func(repairWorld){master, private, func(w repairWorld) {
			runGit(w.t, w.root, "init", "-q")
			runGit(w.t, w.root, "add", "--", claudeDemo+"/SKILL.md")
		}}, inLock: locked, want: rows{claudeDemo: actRefuse}, refuse: []refuseKind{refuseGitTracked}, tracked: []string{claudeDemo}},
		{name: "an_unanswerable_git_probe_refuses_rather_than_migrating", setup: []func(repairWorld){legacy, func(w repairWorld) {
			w.write(".git", "not a gitfile\n")
		}}, inLock: locked, want: rows{sharedDemo: actRefuse}, refuse: []refuseKind{refuseGitUndecided}},
		{name: "an_unlocked_directory_is_never_adopted", setup: []func(repairWorld){legacy}, inLock: unlocked,
			want: rows{sharedDemo: actLeaveForeign}, noop: true},
		{name: "a_private_copy_never_wins_adoption_over_the_shared_slot", setup: []func(repairWorld){private, legacy}, inLock: locked,
			want: rows{sharedDemo: actAdopt, claudeDemo: actLeaveForeign}, adopts: sharedDemo},
		{name: "a_regular_file_at_the_slot_is_refused_not_adopted", setup: []func(repairWorld){func(w repairWorld) {
			w.write(sharedDemo, "not a skill")
		}}, inLock: locked, want: rows{sharedDemo: actRefuse}, refuse: []refuseKind{refuseReferrerIsNotADir}},
		{name: "a_broken_link_is_planned_for_relink_once_a_master_exists", setup: []func(repairWorld){master, broken}, inLock: locked,
			want: rows{claudeDemo: actRelink}},
		{name: "a_broken_link_with_no_master_refuses_instead_of_linking_to_nothing", setup: []func(repairWorld){broken}, inLock: locked,
			want: rows{claudeDemo: actRefuse}, refuse: []refuseKind{refuseMasterMissing}},
		{name: "a_master_that_is_a_link_refuses_the_whole_plan", setup: []func(repairWorld){func(w repairWorld) {
			w.skill("elsewhere", "demo", "real")
			w.link("elsewhere/demo", masterDemo)
		}}, inLock: locked, refuse: []refuseKind{refuseMasterIsLink}},
		{name: "a_file_at_the_master_path_refuses_rather_than_certifying_healthy", setup: []func(repairWorld){func(w repairWorld) {
			w.write(masterDemo, "not a dir")
			w.link(masterDemo, claudeDemo)
		}}, inLock: locked, refuse: []refuseKind{refuseMasterIsNotADir}},
		{name: "an_agent_that_reads_it_today_is_granted_an_explicit_referrer/ungranted", setup: []func(repairWorld){master}, inLock: locked,
			want: rows{claudeDemo: actLeave}, noop: true},
		{name: "an_agent_that_reads_it_today_is_granted_an_explicit_referrer/granted", setup: []func(repairWorld){master}, inLock: locked,
			grant: []model.AgentType{"claude"}, want: rows{claudeDemo: actCreate}},
		{name: "a_healthy_link_beside_a_live_master_plans_nothing", setup: []func(repairWorld){master, func(w repairWorld) {
			w.link(masterDemo, claudeDemo)
		}}, inLock: locked, want: rows{claudeDemo: actLeave}, noop: true},
		{name: "an_aliased_master_refuses_the_whole_plan", setup: []func(repairWorld){master, func(w repairWorld) {
			w.link(".aghub", ".agents/skills")
		}}, inLock: locked, refuse: []refuseKind{refuseAliasedMaster}},
		{name: "npx_forked_copy_plans_a_comparison_never_a_delete", setup: []func(repairWorld){master, legacy}, inLock: locked,
			want: rows{sharedDemo: actQuarantine}},
		{name: "a_directory_that_is_not_a_skill_is_foreign_not_a_fork", setup: []func(repairWorld){master, func(w repairWorld) {
			w.write(claudeDemo+"/DESCRIPTION.md", "a group of skills\n")
			w.skill(claudeDemo, "arxiv", "grouped")
		}}, inLock: locked, want: rows{claudeDemo: actLeaveForeign}, noop: true},
		{name: "an_unreadable_compat_dir_refuses_the_plan_instead_of_a_silent_no_op", setup: []func(repairWorld){master, func(w repairWorld) {
			w.link(masterDemo, sharedDemo)
			w.link(masterDemo, compatDemo)
			denyAccess(w.t, w.at(".clinerules/skills"))
		}}, inLock: locked, want: rows{compatDemo: actRefuse}, refuse: []refuseKind{refuseUnreadableCompat}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newRepairWorld(t)
			for _, setup := range c.setup {
				setup(w)
			}
			p := w.plan("demo", c.inLock, c.grant...)
			for rel, want := range c.want {
				if got := w.row(p, rel); got != want {
					t.Errorf("%s: action %d, want %d", rel, got, want)
				}
			}
			if got := slices.Compact(slices.Sorted(slices.Values(p.refusals()))); !slices.Equal(got, c.refuse) {
				t.Errorf("refusals %v, want %v", got, c.refuse)
			}
			adopts := ""
			if c.adopts != "" {
				adopts = w.at(c.adopts)
				if p.rows[0].action != actAdopt {
					t.Errorf("the Master must be planned first: %+v", p.rows[0])
				}
			}
			if p.adopts() != adopts {
				t.Errorf("adopts %q, want %q", p.adopts(), adopts)
			}
			if p.noop() != c.noop {
				t.Errorf("noop = %t: %+v", p.noop(), p.rows)
			}
			for _, r := range p.rows {
				if r.action == actRefuse && r.refuse == refuseGitTracked {
					if len(c.tracked) != 1 || !slices.Equal(r.tracked, []string{w.at(c.tracked[0])}) {
						t.Errorf("tracked paths %v, want %v", r.tracked, c.tracked)
					}
				}
			}
		})
	}
}

func TestPlanNamesTheSharedSlotOnce(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".agents/skills", "demo", "legacy")
	var shared []plannedReferrer
	for _, r := range w.plan("demo", true).rows {
		if r.shared {
			shared = append(shared, r)
		}
	}
	if len(shared) != 1 || !slices.Equal(shared[0].agents, []model.AgentType{"amp"}) {
		t.Errorf("one directory, one row naming every writer: %+v", shared)
	}
}

func TestPlanGlobalScope(t *testing.T) {
	newRepairWorld(t) // a temp home
	for _, key := range agents.PathOverrideVars {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	home := os.Getenv("HOME")
	plan := planRepair(model.WriteScope{}, "foo", false, nil, output.Log{})
	if want := filepath.Join(home, ".aghub", "foo"); plan.master != want {
		t.Errorf("master %s, want %s", plan.master, want)
	}
	slot := func(id model.AgentType) string {
		for _, r := range plan.rows {
			if slices.Contains(r.agents, id) {
				return r.path
			}
		}
		return "none"
	}
	// An agent with a private dir gets that one, which is what makes its grant
	// revocable alone; cline and warp only have the shared slot.
	for id, dir := range map[model.AgentType]string{
		"codex": ".codex/skills", "cursor": ".cursor/skills", "cline": ".agents/skills", "warp": ".agents/skills",
	} {
		if got, want := slot(id), filepath.Join(home, dir, "foo"); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
}

// What readersOf answers decides who is granted a Referrer.
func TestReadersSeedThePlan(t *testing.T) {
	const antigravity, cline = ".agent/skills/demo", compatDemo
	category := func(w repairWorld) {
		w.write(antigravity+"/DESCRIPTION.md", "grouped skills\n")
		w.skill(antigravity, "arxiv", "grouped")
	}
	for _, c := range []struct {
		name  string
		setup func(w repairWorld)
		agent model.AgentType
		reads bool
		slot  string
		want  repairAction
	}{
		{"readers_of_ignores_a_same_named_category_dir_with_no_root_skill_md", category,
			"antigravity", false, sharedDemo, actLeave},
		{"readers_of_treats_an_unreadable_same_named_dir_as_not_a_reader", func(w repairWorld) {
			category(w)
			denyAccess(w.t, w.at(antigravity))
		}, "antigravity", false, sharedDemo, actLeave},
		{"readers_of_ignores_a_same_named_regular_file", func(w repairWorld) { w.write(antigravity, "not a skill directory") },
			"antigravity", false, sharedDemo, actLeave},
		{"readers_of_counts_only_a_definitively_dangling_link/a link to another real skill", func(w repairWorld) {
			w.skill("other", "demo", "theirs")
			w.link("other/demo", antigravity)
		}, "antigravity", true, ".agent/skills/demo", actRelink},
		{"readers_of_counts_a_dangling_compat_referrer_as_a_reader", func(w repairWorld) { w.link("gone", cline) },
			"cline", true, clineDemo, actCreate},
		{"readers_of_still_excludes_an_unreadable_compat_directory", func(w repairWorld) {
			w.mkdir(cline)
			denyAccess(w.t, w.at(cline))
		}, "cline", false, clineDemo, actLeave},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newRepairWorld(t)
			w.skill(".aghub", "demo", "master")
			c.setup(w)
			readers := readersOf(roster(w.scope()), "demo")
			if slices.Contains(readers, c.agent) != c.reads {
				t.Errorf("readers %v: %s = %t", readers, c.agent, !c.reads)
			}
			if got := w.row(w.plan("demo", true, readers...), c.slot); got != c.want {
				t.Errorf("%s: action %d, want %d", c.slot, got, c.want)
			}
		})
	}
	// A file is as definite an absence as nothing at all, never "unknown".
	w := newRepairWorld(t)
	w.write("plain-file", "x")
	if got := rootMarker(w.at("plain-file")); got != markerAbsent {
		t.Errorf("rootMarker of a file = %v", got)
	}
}

func TestGitProbeGivesUpOnAHungGit(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".agents/skills", "demo", "x")
	w.mkdir(".git")
	w.write("bin/git", "#!/bin/sh\nexec sleep 30\n")
	w.check(os.Chmod(w.at("bin/git"), 0o755))
	t.Setenv("PATH", w.at("bin")+":"+os.Getenv("PATH"))
	defer func(d time.Duration) { gitProbeTimeout = d }(gitProbeTimeout)
	gitProbeTimeout = 200 * time.Millisecond
	started := time.Now()
	if got := gitTracked(w.at(sharedDemo)); got != gitUndecided {
		t.Errorf("a hung git answered %d", got)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the probe took %s", took)
	}
	w.write("bin/git", "#!/bin/sh\nexit 0\n")
	gitProbeTimeout = 10 * time.Second
	if got := gitTracked(w.at(sharedDemo)); got != gitYes {
		t.Errorf("a quick git answered %d", got)
	}
}
