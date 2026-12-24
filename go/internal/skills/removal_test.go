package skills

// Ports of the unit tests of removal.rs and prune.rs, project scope unless the
// global lock is the point.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// isolate points every home the removal reads at temp dirs.
func isolate(t *testing.T) string {
	t.Helper()
	home := tempDir(t)
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("AGHUB_DATA_DIR", filepath.Join(home, "app"))
	for _, key := range []string{"XDG_CONFIG_HOME", "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "HERMES_HOME"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	return home
}

func projectRemover(t *testing.T) (Remover, string) {
	t.Helper()
	isolate(t)
	root := tempDir(t)
	return Remover{Mutation: Mutation{Scope: model.WriteScope{ProjectRoot: root}, Probe: func(model.AgentType) {},
		Load: func(agent model.AgentType) ([]model.Skill, error) {
			return ReadDirs(agents.Get(agent).SkillReadPaths(root, model.ProjectOnly))
		}}}, root
}

// referred is a skill as claude discovers it through a link to master.
func referred(t *testing.T, master, dir string) model.Skill {
	t.Helper()
	at := filepath.Join(dir, "foo")
	link(t, master, at)
	source, canonical := filepath.Join(at, "SKILL.md"), filepath.Join(master, "SKILL.md")
	return model.Skill{Name: "foo", SourcePath: &source, CanonicalPath: &canonical}
}

func there(path string) bool { _, err := os.Lstat(path); return err == nil }

func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs unix file modes")
	}
}

func lockDir(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

func TestContainment(t *testing.T) {
	root, outside := tempDir(t), tempDir(t)
	sub := writeSkill(t, filepath.Join(root, "skills", "a"), "a")
	if !containedIn(sub, []string{root}, true) {
		t.Error("a dir inside the root is contained")
	}
	if containedIn(root, []string{root}, true) {
		t.Error("the root itself is not strictly contained")
	}
	writeSkill(t, filepath.Join(outside, "evil"), "evil")
	link(t, filepath.Join(outside, "evil"), filepath.Join(root, "evil"))
	if containedIn(filepath.Join(root, "evil"), []string{root}, false) {
		t.Error("a link escaping the root must be refused")
	}
	alias := filepath.Join(tempDir(t), "alias")
	link(t, root, alias)
	if !containedIn(filepath.Join(alias, "skills", "a"), []string{alias}, false) {
		t.Error("a target under a linked root is contained")
	}
}

func TestPlanUnlinksOnlyTheTargetedSkill(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	skill := referred(t, master, claude)
	stray := filepath.Join(claude, "other")
	gone := filepath.Join(root, "nowhere")
	writeSkill(t, gone, "x")
	link(t, gone, stray)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	plan := r.plan(skill, claude, []string{claude}, false, nil)
	if has(plan.paths, stray) || !has(plan.paths, filepath.Join(claude, "foo")) {
		t.Errorf("planned %v", plan.paths)
	}
}

func TestPlanNeverSchedulesAnOutOfTreeMaster(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, "outside", "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	plan := r.plan(referred(t, master, claude), "", []string{claude}, true, nil)
	if !has(plan.paths, filepath.Join(claude, "foo")) || has(plan.paths, master) || !has(plan.skipped, master) {
		t.Errorf("paths %v, skipped %v", plan.paths, plan.skipped)
	}
}

// A referrer that cannot be inspected keeps the Master rather than counting as
// no referrer.
func TestPlanKeepsTheMasterWhenAReferrerCannotBeInspected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a junction cannot point through a file")
	}
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	claude, cursor := filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".cursor", "skills")
	skill := referred(t, master, claude)
	write(t, filepath.Join(root, "file"), "x")
	link(t, filepath.Join(root, "file", "foo"), filepath.Join(cursor, "other"))
	dirs := []string{claude, cursor}

	plan := r.plan(skill, "", dirs, true, nil)
	if has(plan.paths, master) || !has(plan.skipped, master) {
		t.Errorf("paths %v, skipped %v", plan.paths, plan.skipped)
	}
	if err := os.Remove(filepath.Join(claude, "foo")); err != nil {
		t.Fatal(err)
	}
	if orphan := r.plan(skill, "", dirs, true, nil); len(orphan.paths) != 0 || !orphan.masterKept {
		t.Errorf("an unlinked Master behind an inspection error is kept: %+v", orphan)
	}
}

func TestExternalReferrerIsFoundByWhatItPointsAt(t *testing.T) {
	root := tempDir(t)
	master := filepath.Join(root, ".agents", "skills", "demo")
	write(t, filepath.Join(master, "SKILL.md"), "\xff")
	peer := filepath.Join(root, ".gemini", "skills")
	referrer := filepath.Join(peer, "team", "legacy")
	link(t, master, referrer)
	got, ok := externalReferrer(master, []string{peer}, "demo", func(string) bool { return false }, nil)
	if !ok || !samePath(got, referrer) {
		t.Errorf("got %q, %t", got, ok)
	}
}

func TestExecuteRemoval(t *testing.T) {
	root := tempDir(t)
	first := writeSkill(t, filepath.Join(root, "first"), "first")
	removed, skipped, failed := executeRemoval([]string{root}, []string{root})
	if len(removed) != 0 || len(failed) != 0 || len(skipped) != 1 || !there(first) {
		t.Errorf("the root itself: removed %v, skipped %v, failed %v", removed, skipped, failed)
	}
	removed, skipped, failed = executeRemoval([]string{first}, []string{tempDir(t)})
	if len(removed) != 0 || len(failed) != 0 || len(skipped) != 1 || !there(first) {
		t.Errorf("outside the roots: removed %v, skipped %v, failed %v", removed, skipped, failed)
	}
	target := writeSkill(t, filepath.Join(root, "target"), "target")
	link(t, target, filepath.Join(root, "link"))
	removed, _, failed = executeRemoval([]string{filepath.Join(root, "link")}, []string{root})
	if len(removed) != 1 || len(failed) != 0 || there(filepath.Join(root, "link")) || !there(filepath.Join(target, "SKILL.md")) {
		t.Errorf("a link is unlinked, not followed: removed %v, failed %v", removed, failed)
	}
}

func TestExecuteRemovalContinuesAfterAFailure(t *testing.T) {
	unixOnly(t)
	root := tempDir(t)
	first, second := writeSkill(t, filepath.Join(root, "a"), "a"), writeSkill(t, filepath.Join(root, "c"), "c")
	blocked := writeSkill(t, filepath.Join(root, "blocked", "b"), "b")
	lockDir(t, filepath.Join(root, "blocked"), 0o500)
	removed, _, failed := executeRemoval([]string{first, blocked, second}, []string{root})
	if len(removed) != 2 || len(failed) != 1 || there(first) || there(second) || !there(blocked) {
		t.Errorf("removed %v, failed %v", removed, failed)
	}
}

// The forked directory holds the only copy of its bytes, so the refusal has to
// land before anything is removed.
func TestSettleRefusesAForkedCopyBeforeDeleting(t *testing.T) {
	r, root := projectRemover(t)
	writeSkill(t, filepath.Join(root, ".aghub", "forked"), "forked")
	forked := filepath.Join(root, ".agents", "skills", "forked")
	write(t, filepath.Join(forked, "SKILL.md"), "bytes only here")
	_, err := r.settle(removalPlan{paths: []string{forked}}, verdict{kind: verdictRemoved}, true, false, model.Claude,
		[]string{root}, "forked")
	if err == nil || !there(filepath.Join(forked, "SKILL.md")) {
		t.Fatal("a forked copy must refuse the commit:", err)
	}
}

func TestSettleReportsASkippedPathAsPartial(t *testing.T) {
	r, root := projectRemover(t)
	dir := writeSkill(t, filepath.Join(root, "skills", "skipped"), "skipped")
	out, err := r.settle(removalPlan{paths: []string{dir}}, verdict{kind: verdictRemoved}, true, false, model.Claude,
		[]string{tempDir(t)}, "skipped")
	if err != nil || out.verdict.kind != verdictPartial || !out.executed || len(out.plan.paths) != 0 ||
		!has(out.plan.skipped, dir) || !there(dir) {
		t.Errorf("%+v, %v", out, err)
	}
}

func TestGitTrackedCopyIsKept(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r, root := projectRemover(t)
	slot := writeSkill(t, filepath.Join(root, ".agents", "skills", "s"), "s")
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(root, "init", "-q")
	everyone := model.AllAgents
	if kind, _ := r.keepReason(slot, nil, "s", everyone); kind != keepNone {
		t.Errorf("untracked: kept as %d", kind)
	}
	git(root, "add", "--", ".agents/skills/s/SKILL.md")
	// The probe must not follow the caller's repository.
	other := tempDir(t)
	git(other, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	if kind, _ := r.keepReason(slot, nil, "s", everyone); kind != keepGitTracked {
		t.Errorf("tracked: kept as %d", kind)
	}
}

func TestNestedMasterUnderTheStoreCounts(t *testing.T) {
	r, root := projectRemover(t)
	for _, dir := range []string{".agents/skills/flat", ".agents/skills/team/foo"} {
		if !r.universalMaster(writeSkill(t, filepath.Join(root, filepath.FromSlash(dir)), "x")) {
			t.Error(dir)
		}
	}
	if r.universalMaster(writeSkill(t, filepath.Join(root, ".claude", "skills", "x"), "x")) {
		t.Error("a private dir is no Master")
	}
}

// A dotfiles layout: cursor's skills dir is a link to claude's.
func TestPrivateDirSharedByALinkIsProtected(t *testing.T) {
	r, root := projectRemover(t)
	skill := writeSkill(t, filepath.Join(root, ".claude", "skills", "x"), "x")
	link(t, filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".cursor", "skills"))
	dirs := allSkillDirs(root, model.ProjectOnly)
	for _, one := range []model.AgentType{model.Claude, model.Cursor} {
		if kind, _ := r.keepReason(skill, dirs, "x", []model.AgentType{one}); kind == keepNone {
			t.Errorf("%s alone: another reader must keep the directory", one)
		}
	}
	if kind, _ := r.keepReason(skill, dirs, "x", model.AllAgents); kind != keepNone {
		t.Errorf("every reader named: kept as %d", kind)
	}
}
