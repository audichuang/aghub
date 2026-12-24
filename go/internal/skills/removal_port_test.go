package skills

// The rest of the unit tests of removal.rs. The by_path_* ones are left out:
// removal by path is an API route, which the CLI does not have.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// removerFor is a Remover over the real discovery, "" for the global scope.
func removerFor(root string) Remover {
	scope := model.GlobalOnly
	if root != "" {
		scope = model.ProjectOnly
	}
	load := func(agent model.AgentType) ([]model.Skill, error) {
		return ReadDirs(agents.Get(agent).SkillReadPaths(root, scope))
	}
	return Remover{Mutation: Mutation{Scope: model.WriteScope{ProjectRoot: root}, Probe: func(model.AgentType) {}, Load: load},
		LoadAll: func() []AgentSkills {
			var out []AgentSkills
			for _, agent := range model.AllAgents {
				found, _ := load(agent)
				out = append(out, AgentSkills{agent, found})
			}
			return out
		}}
}

// disable turns agents off the way the settings file does.
func disable(t *testing.T, off ...model.AgentType) {
	t.Helper()
	names := []string{}
	for _, agent := range off {
		names = append(names, `"`+string(agent)+`"`)
	}
	write(t, filepath.Join(os.Getenv("AGHUB_DATA_DIR"), "agents.json"), `{"disabled":[`+strings.Join(names, ",")+`]}`)
}

// disableAllBut leaves only on enabled.
func disableAllBut(t *testing.T, on ...model.AgentType) {
	t.Helper()
	disable(t, slices.DeleteFunc(slices.Clone(model.AllAgents), func(a model.AgentType) bool { return slices.Contains(on, a) })...)
}

// layout is the project Master foo linked into claude and cursor.
func layout(t *testing.T) (r Remover, root, master string, dirs []string) {
	t.Helper()
	r, root = projectRemover(t)
	master = writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	for _, dir := range []string{".claude", ".cursor"} {
		slot := filepath.Join(root, dir, "skills")
		link(t, master, filepath.Join(slot, "foo"))
		dirs = append(dirs, slot)
	}
	return r, root, master, dirs
}

// linked is the skill as discovered through the link in dir.
func linked(master, dir string) model.Skill {
	source, canonical := filepath.Join(dir, "foo", "SKILL.md"), filepath.Join(master, "SKILL.md")
	return model.Skill{Name: "foo", SourcePath: &source, CanonicalPath: &canonical}
}

func direct(dir string) model.Skill {
	source := filepath.Join(dir, "SKILL.md")
	return model.Skill{Name: "foo", SourcePath: &source}
}

func TestStrictContainmentRejectsNestedRoots(t *testing.T) {
	outer := filepath.Join(tempDir(t), "outer")
	inner := filepath.Join(outer, "inner")
	skill := writeSkill(t, filepath.Join(inner, "skill"), "skill")
	roots := []string{outer, inner}
	for path, want := range map[string]bool{outer: false, inner: false, skill: true} {
		if got := containedIn(path, roots, true); got != want {
			t.Errorf("%s: %t", path, got)
		}
	}
}

func TestAllowedRoots(t *testing.T) {
	isolate(t)
	dir := tempDir(t)
	agent := filepath.Join(dir, "skills")
	if err := os.Mkdir(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "does-not-exist")
	roots := allowedRoots([]string{agent, missing}, "")
	if !has(roots, resolved(agent)) || has(roots, missing) {
		t.Errorf("%v", roots)
	}
}

func TestSkillRootIsTheParentOfTheCanonicalMarker(t *testing.T) {
	master := writeSkill(t, filepath.Join(tempDir(t), ".agents", "skills", "foo"), "foo")
	if got := Root(linked(master, filepath.Dir(master))); !samePath(got, master) {
		t.Errorf("%s", got)
	}
}

func TestPlanAllAgentsCollectsTheMasterAndEveryLink(t *testing.T) {
	r, _, master, dirs := layout(t)
	plan := r.plan(linked(master, dirs[0]), "", dirs, true, nil)
	want := []string{master, filepath.Join(dirs[0], "foo"), filepath.Join(dirs[1], "foo")}
	if !plan.symlinks || !plan.needsConfirm || len(plan.skipped) != 0 || len(plan.paths) != len(want) {
		t.Fatalf("%+v", plan)
	}
	for _, path := range want {
		if !has(plan.paths, path) {
			t.Errorf("%s not planned: %v", path, plan.paths)
		}
	}
}

func TestPlanAllAgentsKeepsForADisabledAgent(t *testing.T) {
	r, _, master, dirs := layout(t)
	disable(t, model.Cursor)
	plan := r.plan(linked(master, dirs[0]), "", dirs, true, nil)
	if !slices.Equal(plan.paths, []string{filepath.Join(dirs[0], "foo")}) || !has(plan.skipped, master) {
		t.Errorf("paths %v, skipped %v", plan.paths, plan.skipped)
	}
	// Naming the disabled agent is consent to touch it.
	plan = r.plan(linked(master, dirs[0]), "", dirs, true, []model.AgentType{model.Claude, model.Cursor})
	if !has(plan.paths, filepath.Join(dirs[1], "foo")) || !has(plan.paths, master) || len(plan.skipped) != 0 {
		t.Errorf("paths %v, skipped %v", plan.paths, plan.skipped)
	}
}

// One agent's removal keeps the Master while anyone else reaches it.
func TestPlanSingleAgentKeepsAReferencedMaster(t *testing.T) {
	r, root, master, dirs := layout(t)
	claude := dirs[0]
	for _, readers := range [][]string{dirs, {claude, filepath.Join(root, ".agents", "skills")}} {
		plan := r.plan(linked(master, claude), claude, readers, false, nil)
		if !has(plan.paths, filepath.Join(claude, "foo")) || has(plan.paths, master) || !has(plan.skipped, master) ||
			has(plan.paths, filepath.Join(dirs[1], "foo")) {
			t.Errorf("readers %v: paths %v, skipped %v", readers, plan.paths, plan.skipped)
		}
	}
}

func TestPlanWithoutATargetSchedulesNothing(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if plan := r.plan(linked(master, claude), claude, []string{claude}, false, nil); len(plan.paths) != 0 {
		t.Errorf("%v", plan.paths)
	}
}

func TestPlanCopies(t *testing.T) {
	r, root := projectRemover(t)
	claude, cursor := filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".cursor", "skills")
	mine, theirs := writeSkill(t, filepath.Join(claude, "foo"), "foo"), writeSkill(t, filepath.Join(cursor, "foo"), "foo")
	dirs := []string{claude, cursor}

	one := r.plan(direct(mine), claude, dirs, false, nil)
	if one.symlinks || one.needsConfirm || !has(one.paths, mine) || has(one.paths, theirs) {
		t.Errorf("one agent: %+v", one)
	}
	every := r.plan(direct(mine), claude, dirs, true, nil)
	if every.symlinks || !every.needsConfirm || len(every.paths) != 2 || !has(every.paths, mine) || !has(every.paths, theirs) {
		t.Errorf("all agents: %+v", every)
	}
}

// A real directory in the shared slot another agent links to is not a copy to
// delete.
func TestPlanCopyKeepsALinkedMaster(t *testing.T) {
	r, root := projectRemover(t)
	universal := filepath.Join(root, ".agents", "skills")
	master := writeSkill(t, filepath.Join(universal, "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	link(t, master, filepath.Join(claude, "foo"))
	plan := r.plan(direct(master), universal, []string{universal, claude}, false, nil)
	if plan.symlinks || has(plan.paths, master) || !has(plan.skipped, master) {
		t.Errorf("%+v", plan)
	}
}

func TestPlanCollectsTheMasterWithItsLastReferrer(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	link(t, master, filepath.Join(claude, "foo"))
	dirs := []string{claude}
	plan := r.plan(linked(master, claude), claude, dirs, false, nil)
	if !has(plan.paths, master) || !has(plan.paths, filepath.Join(claude, "foo")) || len(plan.skipped) != 0 {
		t.Fatalf("paths %v, skipped %v", plan.paths, plan.skipped)
	}
	_, _, failed := executeRemoval(plan.paths, allowedRoots(dirs, root))
	if len(failed) != 0 || there(master) || there(filepath.Join(claude, "foo")) {
		t.Errorf("failed %v", failed)
	}
}

func TestExecuteRemovalOfADirAndAMissingPath(t *testing.T) {
	root := tempDir(t)
	dir := writeSkill(t, filepath.Join(root, "skills", "foo"), "foo")
	removed, skipped, failed := executeRemoval([]string{dir, filepath.Join(root, "skills", "gone")}, []string{filepath.Join(root, "skills")})
	if !slices.Equal(removed, []string{dir}) || len(skipped) != 0 || len(failed) != 0 || there(dir) {
		t.Errorf("removed %v, skipped %v, failed %v", removed, skipped, failed)
	}
}

// The shape check runs before the first delete.
func TestSettleRefusesARenamedForkInTheSharedSlot(t *testing.T) {
	r, root := projectRemover(t)
	writeSkill(t, filepath.Join(root, ".aghub", "renamed-fork"), "renamed-fork")
	forked := writeSkill(t, filepath.Join(root, ".agents", "skills", "renamed-fork-dir"), "renamed-fork")
	_, err := r.settle(removalPlan{paths: []string{forked}}, verdict{kind: verdictRemoved}, true, false, model.Claude,
		[]string{root}, "renamed-fork")
	if err == nil || !strings.Contains(err.Error(), "renamed-fork-dir") || !there(filepath.Join(forked, "SKILL.md")) {
		t.Fatal("the fork must refuse the commit:", err)
	}
}

// removal.rs prune_status_default_is_not_run, removal_outcome_carries_prune_field
// and noop_is_idempotent_delete_success_shape, and verdict.rs' noop rows.
func TestNoopAndPruneStatus(t *testing.T) {
	if got := wire(t, PruneStatus{}); len(got) != 0 {
		t.Errorf("a prune that did not run says nothing: %v", got)
	}
	if got := wire(t, PruneStatus{Pruned: []string{"a"}}); !slices.Equal(got["pruned_lock_entries"].([]any), []any{"a"}) {
		t.Errorf("%v", got)
	}
	r, root := projectRemover(t)
	absent := r.noop("foo")
	write(t, filepath.Join(root, "skills-lock.json"), lockOf("1", "foo"))
	lockOnly := r.noop("foo")
	if absent.verdict.kind != verdictAbsent || lockOnly.verdict.kind != verdictLockOnly {
		t.Errorf("%+v %+v", absent.verdict, lockOnly.verdict)
	}
	for _, n := range []removalOutcome{absent, lockOnly} {
		if n.executed || !n.absent || len(n.plan.paths)+len(n.plan.skipped) != 0 || n.plan.needsConfirm {
			t.Errorf("%+v", n)
		}
		if view := viewOf(t, n, false); view.Outcome != removalAbsent || !view.Success || view.Executed || len(view.Paths) != 0 {
			t.Errorf("%+v", view)
		}
	}
}

func TestGlobalAgentSkillDirsAreNotEmpty(t *testing.T) {
	isolate(t)
	if len(allSkillDirs("", model.GlobalOnly)) == 0 {
		t.Error("agents define global skill dirs")
	}
}

// removal.rs single_agent_keep_reason_covers_both_criteria, the two
// aghub_store / empty_request ones included.
func TestKeepReason(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "shared"), "shared")
	copied := writeSkill(t, filepath.Join(root, ".codex", "skills", "linked"), "linked")
	claude := filepath.Join(root, ".claude", "skills")
	claudeLink := filepath.Join(claude, "linked")
	link(t, copied, claudeLink)
	lone := writeSkill(t, filepath.Join(root, ".codex", "skills", "lone"), "lone")
	store := writeSkill(t, filepath.Join(root, ".aghub", "mstr"), "mstr")
	dirs := []string{claude, filepath.Join(root, ".codex", "skills")}
	two := []model.AgentType{model.Cursor, model.OpenCode}
	three := []model.AgentType{model.Claude, model.Cursor, model.OpenCode}

	check := func(what, dir, name string, requested []model.AgentType, want keepKind, wantLink string) {
		t.Helper()
		kind, got := r.keepReason(dir, dirs, name, requested)
		if kind != want || wantLink != "" && !samePath(got, wantLink) {
			t.Errorf("%s: kind %d (%q), want %d", what, kind, got, want)
		}
	}
	check("unlinked shared master", master, "shared", nil, keepMaster, "")
	check("linked copy", copied, "linked", nil, keepReferrer, claudeLink)
	check("lone copy", lone, "lone", nil, keepNone, "")
	check("store dir, two named", store, "mstr", two, keepMaster, "")
	check("store dir, everyone named", store, "mstr", model.AllAgents, keepMaster, "")
	check("shared master, everyone named", master, "shared", model.AllAgents, keepNone, "")
	disableAllBut(t, two...)
	check("an unnamed disabled reader still keeps", master, "shared", []model.AgentType{model.Cursor}, keepMaster, "")
	check("both enabled readers named", master, "shared", two, keepNone, "")
	disableAllBut(t, three...)
	check("the link goes with its owner", copied, "linked", three, keepNone, "")
	check("the link's owner not named", copied, "linked", two, keepReferrer, claudeLink)
}

func TestKeepReasonPrivateDirSharedByALink(t *testing.T) {
	r, root := projectRemover(t)
	skill := writeSkill(t, filepath.Join(root, ".claude", "skills", "x"), "x")
	link(t, filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".cursor", "skills"))
	if err := os.MkdirAll(filepath.Join(root, ".opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	disableAllBut(t, model.Claude, model.Cursor, model.OpenCode)
	dirs := allSkillDirs(root, model.ProjectOnly)
	for _, one := range []model.AgentType{model.Claude, model.Cursor} {
		if kind, _ := r.keepReason(skill, dirs, "x", []model.AgentType{one}); kind != keepMaster {
			t.Errorf("%s alone: %d", one, kind)
		}
	}
	for _, requested := range [][]model.AgentType{{model.Claude, model.Cursor}, nil} {
		if kind, _ := r.keepReason(skill, dirs, "x", requested); kind != keepNone {
			t.Errorf("%v: %d", requested, kind)
		}
	}
	private := filepath.Join(root, "private-project")
	other := writeSkill(t, filepath.Join(private, ".claude", "skills", "y"), "y")
	if err := os.MkdirAll(filepath.Join(private, ".cursor", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if kind, _ := removerFor(private).keepReason(other, allSkillDirs(private, model.ProjectOnly), "y", []model.AgentType{model.Claude}); kind != keepNone {
		t.Errorf("a private copy with no co-reader: %d", kind)
	}
}

func TestLinkReferrers(t *testing.T) {
	r, root := projectRemover(t)
	master := writeSkill(t, filepath.Join(root, ".agents", "skills", "foo"), "foo")
	claude := filepath.Join(root, ".claude", "skills")
	at := filepath.Join(claude, "foo")
	link(t, master, at)
	// On Windows these are junctions.
	if got, ok := externalReferrer(master, []string{claude}, "foo", func(string) bool { return false }, nil); !ok || !samePath(got, at) {
		t.Errorf("%q %t", got, ok)
	}
	if plan := r.plan(linked(master, claude), claude, []string{claude}, false, nil); !plan.symlinks || !has(plan.paths, at) {
		t.Errorf("%+v", plan)
	}
}

func TestUniversalMasters(t *testing.T) {
	r, root := projectRemover(t)
	store := writeSkill(t, filepath.Join(root, ".aghub", "foo"), "foo")
	decoy := writeSkill(t, filepath.Join(root, ".claude", "skills", "agents", "skills", "foo"), "foo")
	shared := filepath.Join(root, ".agents", "skills")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if !r.universalMaster(store) || !has(allowedRoots(nil, root), resolved(filepath.Join(root, ".aghub"))) {
		t.Error("the .aghub store is shared and allow-listed")
	}
	for _, path := range []string{decoy, shared, filepath.Join(shared, "ghost")} {
		if r.universalMaster(path) {
			t.Error(path, "is no Master")
		}
	}
	p := filepath.FromSlash("/p")
	roots := storeRoots(p)
	if !has(roots, filepath.Join(p, ".agents", "skills")) || !slices.ContainsFunc(roots, func(r string) bool {
		return strings.HasSuffix(filepath.ToSlash(r), "/agents/skills") && !strings.HasSuffix(filepath.ToSlash(r), ".agents/skills")
	}) {
		t.Errorf("%v", roots)
	}
}

// git answers for the repository of the path, whatever the environment says.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func windowsHomeIgnoresEnv(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Windows home ignores the environment")
	}
}
