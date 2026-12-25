//go:build !windows

// Ports of the unit tests of skills/repair.rs and of the planning half of
// skills/shape.rs (the rest of the latter: skills_test.go, shape_unix_test.go).

package skills

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

type repairWorld struct {
	t    *testing.T
	root string
}

// newRepairWorld is a project under a temp dir, with a temp home and app data
// so that no run reads the developer's.
func newRepairWorld(t *testing.T) repairWorld {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("AGHUB_DATA_DIR", filepath.Join(home, "app"))
	w := repairWorld{t, root}
	w.mkdir(".claude")
	return w
}

func (w repairWorld) at(rel string) string { return filepath.Join(w.root, rel) }

func (w repairWorld) check(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w repairWorld) mkdir(rel string) { w.check(os.MkdirAll(w.at(rel), 0o755)) }

func (w repairWorld) write(rel, content string) {
	w.mkdir(filepath.Dir(rel))
	w.check(os.WriteFile(w.at(rel), []byte(content), 0o644))
}

func (w repairWorld) skill(dir, name, body string) {
	w.write(dir+"/"+name+"/SKILL.md", "---\nname: "+name+"\ndescription: "+body+"\n---\n")
}

func (w repairWorld) link(target, rel string) {
	w.mkdir(filepath.Dir(rel))
	w.check(os.Symlink(w.at(target), w.at(rel)))
}

func (w repairWorld) lockNames(names ...string) {
	var entries []string
	for _, n := range names {
		entries = append(entries, `"`+n+`":{"source":"o/r","sourceType":"github","computedHash":"deadbeef"}`)
	}
	w.write("skills-lock.json", `{"version":1,"skills":{`+strings.Join(entries, ",")+`}}`)
}

func (w repairWorld) scope() model.WriteScope { return model.WriteScope{ProjectRoot: w.root} }

func (w repairWorld) mutation() Mutation { return Mutation{Scope: w.scope()} }

func (w repairWorld) plan(name string, inLock bool, grant ...model.AgentType) repairPlan {
	return planRepair(w.scope(), name, inLock, grant, output.Log{})
}

func (w repairWorld) execute(plan repairPlan, dryRun bool) RepairReport {
	w.t.Helper()
	report, err := w.mutation().executeRepair(plan, dryRun)
	w.check(err)
	return report
}

func (w repairWorld) repair(name string, inLock, dryRun bool) RepairReport {
	w.t.Helper()
	report, err := w.mutation().repairOne(name, inLock, dryRun)
	w.check(err)
	return report
}

// row is the planned action at rel, -1 when no row is there.
func (w repairWorld) row(plan repairPlan, rel string) repairAction {
	for _, r := range plan.rows {
		if r.path == w.at(rel) {
			return r.action
		}
	}
	return -1
}

func (w repairWorld) linksTo(rel, master string) {
	w.t.Helper()
	if !isLink(w.at(rel)) || !sameObject(w.at(rel), w.at(master)) {
		w.t.Errorf("%s is not a link to %s", rel, master)
	}
}

func (w repairWorld) gone(rel string) {
	w.t.Helper()
	if entryExists(w.at(rel)) {
		w.t.Errorf("%s must not exist", rel)
	}
}

func (w repairWorld) file(rel string) {
	w.t.Helper()
	if info, err := os.Lstat(w.at(rel)); err != nil || !info.Mode().IsRegular() {
		w.t.Errorf("%s must still be a regular file: %v", rel, err)
	}
}

const (
	sharedDemo  = ".agents/skills/demo"
	masterDemo  = ".aghub/demo"
	claudeDemo  = ".claude/skills/demo"
	clineDemo   = ".cline/skills/demo"
	compatDemo  = ".clinerules/skills/demo"
	cursorDemo  = ".cursor/skills/demo"
	codexDemo   = ".codex/skills/demo"
	windsurfDem = ".windsurf/skills/demo"
)

func TestRepairNameThatExistsNowhereIsRefused(t *testing.T) {
	w := newRepairWorld(t)
	for _, dry := range []bool{true, false} {
		r := w.repair("no-such-skill", false, dry)
		if r.Outcome.Kind != Refused || !strings.Contains(r.Outcome.Reason, "no-such-skill") || !strings.Contains(r.Outcome.Fix, "doctor") {
			t.Errorf("dry=%t: %+v", dry, r.Outcome)
		}
	}
	w.gone(".aghub/no-such-skill")
	w.gone(".claude/skills/no-such-skill")
	if r := w.repair("locked-gone", true, true); r.Outcome.Kind != Conformant {
		t.Errorf("locked name with nothing on disk: %+v", r.Outcome)
	}
	// A copy only a compat dir holds still exists.
	w.skill(".clinerules/skills", "foo", "compat")
	if r := w.repair("foo", false, true); strings.Contains(r.Outcome.Reason, "no skill named") {
		t.Errorf("compat copy reported as not found: %+v", r.Outcome)
	}
}

func TestRepairMigrationGivesEachReaderItsOwnReferrer(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".agents/skills", "demo", "legacy")
	w.link(sharedDemo, compatDemo)
	readers := readersOf(roster(w.scope()), "demo")
	if !slices.Contains(readers, "cursor") {
		t.Fatalf("premise: cursor reads the shared slot, got %v", readers)
	}
	report := w.execute(w.plan("demo", true, readers...), false)
	if report.Outcome.Kind != Migrated || !slices.Equal(report.Unlinked, []string{w.at(compatDemo)}) {
		t.Fatalf("one run must migrate and detach: %+v", report)
	}
	w.file(masterDemo + "/SKILL.md")
	w.linksTo(sharedDemo, masterDemo)
	w.linksTo(cursorDemo, masterDemo)
	w.gone(windsurfDem)
	w.gone(compatDemo)
	quarantine := *report.Quarantined
	if !strings.HasPrefix(quarantine, w.at(".aghub/.quarantine/demo")+"/") || !paths.Exists(filepath.Join(quarantine, "SKILL.md")) {
		t.Errorf("the original must be kept under the store: %s", quarantine)
	}
}

func TestRepairRelinksASkillStrandedInACompatDir(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "stranded")
	w.link(masterDemo, compatDemo)
	w.execute(w.plan("demo", true, readersOf(roster(w.scope()), "demo")...), false)
	w.linksTo(clineDemo, masterDemo)
	w.gone(compatDemo)
	w.file(masterDemo + "/SKILL.md")
}

func TestRepairPrivateReferrersAreReportedAndTheSharedSlotStays(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "shared")
	w.link(masterDemo, sharedDemo)
	preview := w.repair("demo", true, true)
	if preview.Outcome.Kind != Relinked || !slices.Contains(preview.Referrers, w.at(codexDemo)) {
		t.Fatalf("%+v", preview)
	}
	w.gone(codexDemo)
	if r := w.repair("demo", true, false); r.Outcome.Kind != Relinked {
		t.Fatalf("%+v", r.Outcome)
	}
	w.linksTo(codexDemo, masterDemo)
	// amp's write slot: everyone else is covered, so only "nobody's write
	// slot" stops the sweep from detaching it.
	w.linksTo(sharedDemo, masterDemo)
}

func TestRepairDisabledAgentsAreLeftAlone(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "shared")
	w.link(masterDemo, clineDemo)
	w.link(masterDemo, compatDemo)
	w.link("nowhere", claudeDemo)
	if !slices.Contains(w.execute(w.plan("demo", true), true).Fused, "amp") {
		t.Fatal("premise: amp is fused")
	}
	disable := func(ids string) {
		app := os.Getenv("AGHUB_DATA_DIR")
		w.check(os.MkdirAll(app, 0o755))
		w.check(os.WriteFile(filepath.Join(app, "agents.json"), []byte(`{"disabled":[`+ids+`]}`), 0o644))
	}
	disable(`"cline","claude","amp"`)
	plan := w.plan("demo", true)
	if w.row(plan, compatDemo) == actUnlink || w.row(plan, claudeDemo) != actLeave {
		t.Errorf("a disabled agent's dirs must not be written: %+v", plan.rows)
	}
	if slices.Contains(w.execute(plan, true).Fused, "amp") {
		t.Error("fused must omit a disabled agent")
	}
	disable("")
	if plan = w.plan("demo", true); w.row(plan, compatDemo) != actUnlink || w.row(plan, claudeDemo) != actRelink {
		t.Errorf("re-enabled: %+v", plan.rows)
	}
}

// The disk can move between planning and writing; the guards are asked again.
func TestRepairDetachRechecksTheDisk(t *testing.T) {
	setup := func(t *testing.T) (repairWorld, repairPlan) {
		w := newRepairWorld(t)
		w.skill(".aghub", "demo", "shared")
		w.link(masterDemo, clineDemo)
		w.link(masterDemo, compatDemo)
		plan := w.plan("demo", true)
		if w.row(plan, compatDemo) != actUnlink {
			t.Fatalf("premise: %+v", plan.rows)
		}
		return w, plan
	}
	t.Run("the entry became a real directory", func(t *testing.T) {
		w, plan := setup(t)
		w.check(os.Remove(w.at(compatDemo)))
		w.skill(".clinerules/skills", "demo", "appeared after planning")
		if r := w.execute(plan, false); len(r.Unlinked) != 0 || r.Outcome.Kind == Tidied {
			t.Errorf("%+v", r)
		}
		w.file(compatDemo + "/SKILL.md")
	})
	t.Run("the covering slot broke", func(t *testing.T) {
		w, plan := setup(t)
		w.check(os.Remove(w.at(clineDemo)))
		if r := w.execute(plan, false); len(r.Unlinked) != 0 || r.Outcome.Kind == Tidied {
			t.Errorf("%+v", r)
		}
		w.linksTo(compatDemo, masterDemo)
	})
}

func TestRepairQuarantineStaysInsideItsDirectory(t *testing.T) {
	w := newRepairWorld(t)
	w.write(".aghub/escape/SKILL.md", "---\nname: ../../escape\ndescription: same\n---\n")
	w.write(".agents/skills/escape/SKILL.md", "---\nname: ../../escape\ndescription: same\n---\n")
	r := w.repair("../../escape", true, false)
	if r.Quarantined == nil || filepath.Dir(*r.Quarantined) != w.at(".aghub/.quarantine/escape") {
		t.Fatalf("%+v", r)
	}
	w.gone("escape")
	w.linksTo(".agents/skills/escape", ".aghub/escape")
}

func TestRepairCompatSweepNeverTakesWhatItMustNot(t *testing.T) {
	cases := map[string]struct {
		setup func(w repairWorld)
		kept  string
	}{
		"a real directory": {func(w repairWorld) {
			w.link(masterDemo, clineDemo)
			w.skill(".clinerules/skills", "demo", "never installed")
		}, compatDemo},
		"a link elsewhere": {func(w repairWorld) {
			w.link(masterDemo, clineDemo)
			w.skill("elsewhere", "demo", "theirs")
			w.link("elsewhere/demo", compatDemo)
		}, compatDemo},
		"the shared write slot": {func(w repairWorld) {
			w.link(masterDemo, sharedDemo)
			w.link(masterDemo, codexDemo)
		}, sharedDemo},
		"the only way in": {func(w repairWorld) { w.link(masterDemo, compatDemo) }, compatDemo},
		"the shared slot through an aliased compat dir": {func(w repairWorld) {
			w.link(masterDemo, sharedDemo)
			w.mkdir(".agent")
			w.check(os.Symlink(w.at(".agents/skills"), w.at(".agent/skills")))
		}, sharedDemo},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newRepairWorld(t)
			w.skill(".aghub", "demo", "shared")
			c.setup(w)
			for _, row := range w.plan("demo", true).rows {
				if row.action == actUnlink && paths.Same(entryIdentity(row.path), entryIdentity(w.at(c.kept))) {
					t.Errorf("%s planned for detach", row.path)
				}
			}
		})
	}
}

// The real roster has no dir two agents read and none writes, so the quorum
// rule is only reachable with a made-up one.
func TestRepairDetachNeedsEveryReaderCovered(t *testing.T) {
	w := newRepairWorld(t)
	w.mkdir("shared")
	shared, entry := w.at("shared"), w.at("shared/demo")
	w.check(os.Symlink(shared, w.at("alias")))
	d := agentDirs{"d", w.at("d"), []string{w.at("d"), shared}}
	onlyD := map[model.AgentType]bool{"d": true}
	both := map[model.AgentType]bool{"d": true, "e": true}
	for name, e := range map[string]agentDirs{
		"private slot":  {"e", w.at("e"), []string{shared}},
		"through alias": {"e", w.at("e"), []string{w.at("alias")}},
	} {
		all := []agentDirs{d, e}
		if unlinkAuthorized(entry, "demo", all, onlyD) || !unlinkAuthorized(entry, "demo", all, both) {
			t.Errorf("%s: the uncovered co-reader must veto, and only it", name)
		}
		if unlinkAuthorized(w.at("unread/demo"), "demo", all, both) {
			t.Errorf("%s: an entry nobody reads is not detachable", name)
		}
	}
	if unlinkAuthorized(entry, "demo", []agentDirs{d, {"e", "", []string{shared}}}, both) {
		t.Error("an agent with no write slot must veto")
	}
}

func TestRepairUnreadableDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Log("root ignores mode bits: nothing to check")
		return
	}
	deny := func(w repairWorld, rel string) {
		w.check(os.Chmod(w.at(rel), 0))
		w.t.Cleanup(func() { os.Chmod(w.at(rel), 0o755) })
	}
	t.Run("compat dir refuses with nothing covered", func(t *testing.T) {
		w := newRepairWorld(t)
		w.skill(".aghub", "demo", "master")
		w.link(masterDemo, compatDemo)
		deny(w, ".clinerules/skills")
		plan := w.plan("demo", true)
		if !slices.ContainsFunc(plan.rows, func(r plannedReferrer) bool {
			return r.action == actRefuse && r.refuse == refuseUnreadableCompat
		}) {
			t.Errorf("%+v", plan.rows)
		}
	})
	t.Run("same-named dir never seeds a grant", func(t *testing.T) {
		w := newRepairWorld(t)
		w.skill(".aghub", "demo", "master")
		w.skill(".agent/skills/demo", "arxiv", "grouped")
		deny(w, ".agent/skills/demo")
		plan := w.plan("demo", true, readersOf(roster(w.scope()), "demo")...)
		if got := w.row(plan, sharedDemo); got != actLeave {
			t.Errorf("shared slot planned %d", got)
		}
	})
}

func TestRepairReadersIgnoreWhatIsNotASkill(t *testing.T) {
	w := newRepairWorld(t)
	entry := ".agent/skills/demo"
	reads := func() bool { return slices.Contains(readersOf(roster(w.scope()), "demo"), "antigravity") }
	w.write(entry, "a regular file")
	if reads() {
		t.Error("a file is not a skill")
	}
	w.check(os.Remove(w.at(entry)))
	w.mkdir("not-a-skill")
	w.link("not-a-skill", entry)
	if reads() {
		t.Error("a link to a directory with no manifest is no grant")
	}
	w.check(os.Remove(w.at(entry)))
	w.link("gone", entry)
	if !reads() {
		t.Error("a dangling link is a stranded Referrer")
	}
}

func TestRepairBatchKeepsGoingAndFailedCopyLeavesNoMaster(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Log("root ignores mode bits: nothing to check")
		return
	}
	w := newRepairWorld(t)
	for _, n := range []string{"alpha", "beta", "gamma"} {
		w.skill(".agents/skills", n, "x")
	}
	w.lockNames("alpha", "beta", "gamma")
	beta := w.at(".agents/skills/beta")
	w.check(os.Chmod(beta, 0))
	t.Cleanup(func() { os.Chmod(beta, 0o755) })
	reports, err := w.mutation().Repair(nil, false)
	w.check(err)
	var got []string
	for _, r := range reports {
		got = append(got, r.Name+" "+r.Outcome.Kind)
	}
	if want := []string{"alpha migrated", "beta failed", "gamma migrated"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	w.linksTo(".agents/skills/alpha", ".aghub/alpha")
	w.gone(".aghub/beta")

	w.check(os.Chmod(beta, 0o755))
	reports, err = w.mutation().Repair(nil, false)
	w.check(err)
	if len(reports) != 1 || reports[0].Name != "beta" || reports[0].Outcome.Kind != Migrated {
		t.Fatalf("the re-run must migrate beta alone: %+v", reports)
	}
	if reports, err = w.mutation().Repair(nil, false); err != nil || len(reports) != 0 {
		t.Fatalf("a healthy batch says nothing: %v %+v", err, reports)
	}
	if kept, _ := os.ReadDir(w.at(".aghub/.quarantine/alpha")); len(kept) != 1 {
		t.Errorf("a no-op re-run quarantined again: %v", kept)
	}
}

func TestRepairReportsADetachAloneAsTidied(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "shared")
	w.link(masterDemo, clineDemo)
	w.link(masterDemo, compatDemo)
	r := w.execute(w.plan("demo", true), false)
	if r.Outcome.Kind != Tidied || !slices.Equal(r.Unlinked, []string{w.at(compatDemo)}) {
		t.Errorf("%+v", r)
	}
	w.gone(compatDemo)
	w.linksTo(clineDemo, masterDemo)
	w.file(masterDemo + "/SKILL.md")
}

func TestRepairLeavesACategoryDirectoryAlone(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "managed")
	w.link(masterDemo, claudeDemo)
	w.write(".grok/skills/demo/DESCRIPTION.md", "grouped skills\n")
	w.skill(".grok/skills/demo", "arxiv", "d")
	plan := w.plan("demo", true)
	if got := w.row(plan, ".grok/skills/demo"); got != actLeaveForeign || !plan.noop() {
		t.Errorf("action %d: %+v", got, plan.rows)
	}
	if r := w.execute(plan, false); r.Outcome.Kind != Conformant || r.Quarantined != nil {
		t.Errorf("%+v", r)
	}
	w.file(".grok/skills/demo/DESCRIPTION.md")
	w.file(".grok/skills/demo/arxiv/SKILL.md")
}

func TestRepairRefusesADivergedForkWithoutWriting(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "master content")
	w.skill(".agents/skills", "demo", "npx wrote something else")
	before, err := os.ReadFile(w.at(sharedDemo + "/SKILL.md"))
	w.check(err)
	r := w.execute(w.plan("demo", true), false)
	if r.Outcome.Kind != Refused || !strings.Contains(r.Outcome.Reason, "differs") ||
		!strings.Contains(r.Outcome.Fix, "diff -r") || !strings.Contains(r.Outcome.Fix, "both copies are preserved") {
		t.Errorf("%+v", r.Outcome)
	}
	if after, _ := os.ReadFile(w.at(sharedDemo + "/SKILL.md")); string(after) != string(before) || r.Quarantined != nil {
		t.Errorf("a refused run wrote: %q, quarantined %v", after, r.Quarantined)
	}
	w.gone(".aghub/.quarantine")
}

func TestRepairReconcilesAnIdenticalForkAsPreviewed(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "same")
	w.skill(".agents/skills", "demo", "same")
	preview := w.execute(w.plan("demo", true), true)
	if preview.Outcome.Kind != Reconciled || !preview.DryRun || isLink(w.at(sharedDemo)) {
		t.Fatalf("%+v", preview)
	}
	w.gone(".aghub/.quarantine")
	r := w.execute(w.plan("demo", true), false)
	if r.Outcome.Kind != Reconciled || r.Quarantined == nil || !paths.Exists(filepath.Join(*r.Quarantined, "SKILL.md")) {
		t.Fatalf("%+v", r)
	}
	w.linksTo(sharedDemo, masterDemo)
}

// A skill only a project lock names is not aghub's to adopt globally.
func TestRepairGlobalIgnoresTheProjectLock(t *testing.T) {
	w := newRepairWorld(t)
	w.lockNames("demo")
	t.Chdir(w.root)
	for _, key := range agents.PathOverrideVars {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	home := repairWorld{t, os.Getenv("HOME")}
	home.skill(".agents/skills", "demo", "legacy")
	name := "demo"
	for _, only := range []*string{nil, &name} {
		reports, err := Mutation{}.Repair(only, false)
		w.check(err)
		if only == nil && len(reports) != 0 || slices.ContainsFunc(reports, func(r RepairReport) bool { return r.Outcome.Kind == Migrated }) {
			t.Errorf("%+v", reports)
		}
		home.gone(masterDemo)
		home.file(sharedDemo + "/SKILL.md")
		if isLink(home.at(sharedDemo)) {
			t.Error("the shared slot became a link")
		}
	}
}

// A crash between linking and swapping leaves a private Referrer pointing at the
// slot; repair must repoint it at the Master, not leave a chain.
func TestRepairStaleLinkIsRepointedAtTheMaster(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".aghub", "demo", "m")
	w.skill(".agents/skills", "demo", "m")
	w.link(sharedDemo, claudeDemo)
	w.execute(w.plan("demo", true), false)
	if target, _ := os.Readlink(w.at(claudeDemo)); target != w.at(masterDemo) {
		t.Errorf("claude points at %s", target)
	}
}

func TestRepairGitProbe(t *testing.T) {
	w := newRepairWorld(t)
	w.skill(".agents/skills", "demo", "authored")
	if got := gitTracked(w.at(sharedDemo)); got != gitNo {
		t.Errorf("no repository: %d", got)
	}
	runGit(t, w.root, "init", "-q")
	if got := gitTracked(w.at(sharedDemo)); got != gitNo {
		t.Errorf("untracked: %d", got)
	}
	runGit(t, w.root, "add", "--", sharedDemo+"/SKILL.md")
	// A hook's environment must not make git answer for another repository.
	other := t.TempDir()
	runGit(t, other, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	if got := gitTracked(w.at(sharedDemo)); got != gitYes {
		t.Errorf("tracked: %d", got)
	}
	os.Unsetenv("GIT_DIR")
	os.Unsetenv("GIT_WORK_TREE")
	w.check(os.RemoveAll(w.at(".git")))
	w.write(".git", "not a gitfile\n")
	if got := gitTracked(w.at(sharedDemo)); got != gitUndecided {
		t.Errorf("unusable repository: %d", got)
	}
}
