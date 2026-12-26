package skills

// Ports of the by_path_*, delete_by_path_* and across_scopes_* tests of
// removal.rs and removal/batch.rs.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

func TestSkillDirAt(t *testing.T) {
	tmp := tempDir(t)
	z := writeSkill(t, filepath.Join(tmp, "z"), "z")
	run := filepath.Join(z, "scripts", "run.sh")
	write(t, run, "x")
	for source, want := range map[string]string{
		z:                                        z,
		filepath.Join(z, "SKILL.md"):             z,
		filepath.Join(tmp, "gone", "SKILL.md"):   filepath.Join(tmp, "gone"),
		filepath.Join(z, "scripts"):              filepath.Join(z, "scripts"),
		filepath.Join(tmp, "gone") + "/SKILL.md": filepath.Join(tmp, "gone"),
	} {
		if got, err := skillDirAt(source); err != nil || got != want {
			t.Errorf("%s: %q %v", source, got, err)
		}
	}
	for _, stray := range []string{run, filepath.Join(z, "gone.txt")} {
		if got, err := skillDirAt(stray); !errors.Is(err, errNotSkillRoot) {
			t.Errorf("%s: %q %v", stray, got, err)
		}
	}
}

func TestSkillDirAtRefusesALoop(t *testing.T) {
	loop := filepath.Join(tempDir(t), "loop")
	loopLink(t, "loop", loop)
	sources := []string{loop, filepath.Join(loop, "SKILL.md")}
	if runtime.GOOS == "windows" {
		sources = sources[:1] // Windows calls a path through a looped link "not found"
	}
	for _, source := range sources {
		if _, err := skillDirAt(source); !errors.Is(err, errUnresolvable) {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestSkillNameAt(t *testing.T) {
	tmp := tempDir(t)
	writeSkill(t, filepath.Join(tmp, "team", "a"), "a")
	write(t, filepath.Join(tmp, "broken", "SKILL.md"), "no frontmatter")
	writeSkill(t, filepath.Join(tmp, "real-name"), "real-name")
	writeSkill(t, filepath.Join(tmp, "my-skill"), "My Skill")
	writeSkill(t, filepath.Join(tmp, "folder-v2"), "real-name")
	for dir, want := range map[string]string{"team": "", "broken": "", "folder-v2": "", "real-name": "real-name", "my-skill": "My Skill"} {
		got, err := skillNameAt(filepath.Join(tmp, dir))
		if got != want || (want == "") != errors.Is(err, errNotSkillRoot) {
			t.Errorf("%s: %q %v", dir, got, err)
		}
	}
}

func skillFile(dir string) string { return filepath.Join(dir, "SKILL.md") }

// refusedAt asserts that a delete at source is an invalid request that mentions
// want and changes nothing under root.
func refusedAt(t *testing.T, r Remover, root, source, want string, agents []model.AgentType) {
	t.Helper()
	// Some refusals come under the lock, whose file is no change.
	release, err := r.Lock("test")
	if err != nil {
		t.Fatal(err)
	}
	release()
	before := tree(t, root)
	for _, dryRun := range []bool{true, false} {
		_, err := r.RemoveAt(source, RemovalRequest{Agents: agents, DryRun: dryRun})
		if err == nil || wireCode(err) != model.CodeInvalidConfig || !strings.Contains(err.Error(), want) {
			t.Errorf("%s (dry=%t): %v", source, dryRun, err)
		} else if want == "'..'" && strings.Contains(err.Error(), root) {
			t.Errorf("the refusal leaks a path: %v", err)
		}
	}
	if after := tree(t, root); after != before {
		t.Errorf("%s changed the disk:\n%s\nvs\n%s", source, before, after)
	}
}

func TestRemoveAtMatchesByNameOnASharedSlot(t *testing.T) {
	r, root := project(t)
	shared := writeSkill(t, slot(root, "agents", "shared"), "shared")
	linked := writeSkill(t, slot(root, "codex", "linked"), "linked")
	link(t, linked, slot(root, "claude", "linked"))
	for _, c := range []struct {
		name, dir string
		agent     model.AgentType
		want      verdictKind
	}{{"shared", shared, model.Cursor, verdictRefused}, {"linked", linked, model.Codex, verdictKept}} {
		byName := remove(t, r, c.name, dry(of(c.agent)))
		byPath, err := r.RemoveAt(skillFile(c.dir), dry(of(c.agent)))
		if err != nil {
			t.Fatal(err)
		}
		a, b := byName.Rows[0], byPath.Rows[0]
		if b.verdict.kind != c.want || a.verdict.kind != b.verdict.kind || a.verdict.reason != b.verdict.reason ||
			!slices.Equal(a.verdict.held, b.verdict.held) || b.message != b.verdict.reason {
			t.Errorf("%s: %+v vs %+v", c.name, a, b)
		}
		if len(byPath.Keepers) == 0 || !slices.Equal(byName.Keepers, byPath.Keepers) {
			t.Errorf("%s: %v vs %v", c.name, byName.Keepers, byPath.Keepers)
		}

		request := of(c.agent)
		request.Name = c.name
		_, errName := r.Remove(request)
		done, errPath := r.RemoveAt(skillFile(c.dir), of(c.agent))
		if c.want == verdictRefused {
			if wireCode(errName) != model.CodeUnsupportedOperation || wireCode(errPath) != model.CodeUnsupportedOperation {
				t.Errorf("%v / %v", errName, errPath)
			}
		} else if errName != nil || errPath != nil || done.Rows[0].verdict.kind != c.want || len(done.Keepers) == 0 {
			t.Errorf("%v / %v %+v", errName, errPath, done)
		}
		if !there(skillFile(c.dir)) {
			t.Error(c.name, "must survive")
		}
	}
}

func TestRemoveAtRemovesThenAnswersAbsent(t *testing.T) {
	r, root := project(t)
	foo := writeSkill(t, slot(root, "claude", "foo"), "foo")
	write(t, filepath.Join(root, "skills-lock.json"), lockOf("1", "foo"))

	preview, err := r.RemoveAt(skillFile(foo), dry(of(model.Claude)))
	if err != nil || preview.Rows[0].outcome != removalPreview || !slices.Equal(preview.Rows[0].paths, []string{foo}) ||
		len(preview.Keepers) != 0 || !slices.Equal(preview.prune.Would, []string{"foo"}) || !there(foo) {
		t.Fatalf("%+v %v", preview, err)
	}
	first, err := r.RemoveAt(skillFile(foo), of(model.Claude))
	if err != nil || first.Rows[0].outcome != removalRemoved || !slices.Equal(first.prune.Pruned, []string{"foo"}) || there(foo) {
		t.Fatalf("%+v %v", first, err)
	}
	second, err := r.RemoveAt(skillFile(foo), of(model.Claude, model.Cursor))
	if err != nil || len(second.Rows) != 2 {
		t.Fatalf("%+v %v", second, err)
	}
	for _, row := range second.Rows {
		if row.outcome != removalAbsent || row.verdict.kind != verdictAbsent || row.Err != nil {
			t.Errorf("%+v", row)
		}
	}
}

// test_by_path_unlinks_junction_keeps_master, on every OS.
func TestRemoveAtUnlinksAReferrerAndKeepsTheMaster(t *testing.T) {
	r, root := project(t)
	held(t, root, "foo", "claude", "cursor")
	master := filepath.Join(root, ".aghub", "foo")
	if _, err := r.RemoveAt(skillFile(slot(root, "claude", "foo")), of(model.Claude)); err != nil {
		t.Fatal(err)
	}
	if there(slot(root, "claude", "foo")) || !there(slot(root, "cursor", "foo")) || !there(skillFile(master)) {
		t.Error(tree(t, root))
	}
	// The last Referrer takes the Master with it.
	if _, err := r.RemoveAt(slot(root, "cursor", "foo"), of(model.Cursor)); err != nil {
		t.Fatal(err)
	}
	if there(slot(root, "cursor", "foo")) || there(master) {
		t.Error(tree(t, root))
	}
}

// Two Masters of one name in the directory: the link does not say which one its
// removal may collect.
func TestRemoveAtRefusesAnAmbiguousName(t *testing.T) {
	r, root := project(t)
	held(t, root, "foo", "claude")
	writeSkill(t, slot(root, "claude", "team/foo"), "foo")
	refusedAt(t, r, root, slot(root, "claude", "foo"), "ambiguous: multiple Masters", []model.AgentType{model.Claude})
}

// A category folder is refused right after the lock is taken, which leaves the
// lock file; a preview takes none.
func TestRemoveAtLocksOnlyToCommit(t *testing.T) {
	r, root := project(t)
	writeSkill(t, slot(root, "claude", "team/a"), "a")
	for _, dryRun := range []bool{true, false} {
		request := of(model.Claude)
		request.DryRun = dryRun
		if _, err := r.RemoveAt(slot(root, "claude", "team"), request); err == nil {
			t.Error("a category folder must be refused")
		}
		if there(lock.Project(root).LockPath()) == dryRun {
			t.Errorf("dry=%t: wrong lock use", dryRun)
		}
	}
}

func TestRemoveAtReportsAFailedDelete(t *testing.T) {
	r, root := project(t)
	foo := writeSkill(t, slot(root, "claude", "foo"), "foo")
	testhome.Restrict(t, foo, 0o555)
	resp, err := r.RemoveAt(foo, of(model.Claude))
	if err != nil || resp.Rows[0].outcome != removalPartial || !there(skillFile(foo)) {
		t.Fatalf("%+v %v", resp, err)
	}
	if view, err := resp.fold(false); err != nil || view.Success || view.Outcome != removalPartial {
		t.Errorf("%+v %v", view, err)
	}
}

func TestRemoveAtRefusesWhatIsNotASkillOfTheAgent(t *testing.T) {
	r, root := project(t)
	outside := writeSkill(t, filepath.Join(tempDir(t), "foo"), "foo")
	refusedAt(t, r, root, skillFile(outside), "not strictly inside an allow-listed skills root", []model.AgentType{model.Claude})
	refusedAt(t, r, root, filepath.Join(root, ".claude", "skills")+"/../../../outside/foo/SKILL.md", "must not contain '..'",
		[]model.AgentType{model.Claude})
	if !there(skillFile(outside)) {
		t.Error("the outside skill must survive")
	}
	refusedAt(t, r, root, outside, "No valid agent was provided", nil)

	z := writeSkill(t, slot(root, "claude", "z"), "z")
	write(t, filepath.Join(z, "scripts", "run.sh"), "#!/bin/sh\n")
	writeSkill(t, slot(root, "claude", "team/a"), "a")
	for _, source := range []string{filepath.Join(z, "scripts"), filepath.Join(z, "scripts", "run.sh"), filepath.Join(z, "gone.txt"),
		slot(root, "claude", "team")} {
		refusedAt(t, r, root, source, "the target must be a skill directory", []model.AgentType{model.Claude})
	}
	refusedAt(t, r, root, z, "is not in agent's skills directories: ", []model.AgentType{model.Claude, model.Codex})

	// No agent reads the Master store.
	disableAllBut(t, model.Cursor)
	writeSkill(t, filepath.Join(root, ".aghub", "store"), "store")
	refusedAt(t, r, root, skillFile(filepath.Join(root, ".aghub", "store")), "is not in agent's skills directories: ",
		[]model.AgentType{model.Cursor})
	refusedAt(t, r, root, root+"/.agents/skills/../../.aghub/store/SKILL.md", "'..'", []model.AgentType{model.Cursor})
}

// Every reader of the slot asks, so only the path checks stand between the
// request and the deletion.
func TestRemoveAtRefusesDotDotAndTheSkillsRoot(t *testing.T) {
	for _, c := range []struct {
		name, folder string
		global       bool
		source       string // after the root
		want         string
	}{
		{"trailing, project shared slot", "agents", false, "/.agents/skills/y/..", "'..'"},
		{"trailing, project private slot", "cursor", false, "/.cursor/skills/y/..", "'..'"},
		{"global trailing", "agents", true, "/.agents/skills/y/..", "'..'"},
		{"middle", "agents", false, "/.agents/skills/y/../z", "'..'"},
		{"before the root, trailing", "agents", false, "/foo/../.agents/skills/y/..", "'..'"},
		{"before the root", "agents", false, "/foo/../.agents/skills/y", "'..'"},
		{"across slots", "agents", false, "/.cursor/skills/../../.agents/skills/y", "'..'"},
		{"root", "agents", false, "/.agents/skills", "strictly"},
		{"marker of the root", "agents", false, "/.agents/skills/SKILL.md", "strictly"},
		{"global root", "agents", true, "/.agents/skills", "strictly"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, root := project(t)
			if c.global {
				r, root = removerFor(""), os.Getenv("HOME")
			}
			dir := filepath.Join(root, "."+c.folder, "skills")
			for _, name := range []string{"y", "z"} {
				writeSkill(t, filepath.Join(dir, name), name)
			}
			for _, sub := range []string{"foo", ".cursor/skills"} {
				if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			readers := r.readersOutside(dir, nil, false)
			if len(readers) == 0 {
				t.Fatal("the slot has no readers")
			}
			refusedAt(t, r, root, root+c.source, c.want, readers)
			if c.want == "strictly" {
				writeSkill(t, dir, "root-skill")
				refusedAt(t, r, root, root+c.source, c.want, readers)
			}
		})
	}
}

func TestRemoveAtAcceptsDotDotInTheProjectRoot(t *testing.T) {
	_, root := project(t)
	for _, name := range []string{"y", "z"} {
		writeSkill(t, slot(root, "agents", name), name)
	}
	if err := os.MkdirAll(filepath.Join(root, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	spelled := root + "/x/.."
	r := removerFor(spelled)
	readers := r.readersOutside(filepath.Join(root, ".agents", "skills"), nil, false)
	resp, err := r.RemoveAt(spelled+"/.agents/skills/y/SKILL.md", of(readers...))
	if err != nil {
		t.Fatal(err)
	}
	if view, err := resp.fold(false); err != nil || !view.Success || view.Outcome != removalRemoved {
		t.Errorf("%+v %v", view, err)
	}
	if there(slot(root, "agents", "y")) || !there(slot(root, "agents", "z")) {
		t.Error(tree(t, root))
	}
}

func TestRemoveAtRefusesPluginOwned(t *testing.T) {
	r, root := project(t)
	inside := writeSkill(t, slot(root, "claude", "own"), "own")
	cache := filepath.Join(tempDir(t), "cache")
	installed := writeSkill(t, filepath.Join(cache, "skills", "own"), "own")
	write(t, filepath.Join(installed, "README.md"), "readme")
	for _, c := range []struct{ source, plugin string }{
		{skillFile(inside), inside},
		{skillFile(installed), cache},
		{filepath.Join(installed, "README.md"), cache}, // not a skill, still the plugin's
	} {
		request := of(model.Claude)
		request.Plugins = []PluginRoot{{"p", c.plugin}}
		if _, err := r.RemoveAt(c.source, request); err == nil || wireCode(err) != model.CodeManagedResource {
			t.Errorf("%s: %v", c.source, err)
		}
		if !there(c.source) {
			t.Error(c.source, "must survive")
		}
	}

	// A link into the plugin resolves outside every skills root.
	target := writeSkill(t, filepath.Join(cache, "skills", "linked"), "linked")
	link(t, target, slot(root, "claude", "linked"))
	request := of(model.Claude)
	request.Plugins = []PluginRoot{{"p", cache}}
	for _, request.DryRun = range []bool{true, false} {
		if _, err := r.RemoveAt(slot(root, "claude", "linked"), request); err == nil || !strings.Contains(err.Error(), "strictly") {
			t.Error(err)
		}
	}
	if !there(skillFile(target)) {
		t.Error("the plugin's skill must survive")
	}
}

func TestRemoveAtRechecksOwnershipUnderTheLock(t *testing.T) {
	r, root := project(t)
	writeSkill(t, slot(root, "claude", "foo"), "foo")
	plugin := filepath.Join(tempDir(t), "plugin")
	owned := writeSkill(t, filepath.Join(plugin, "skills", "foo"), "foo")
	dir := filepath.Join(root, ".claude", "skills")
	changeBetween(t, func() {
		if err := os.Rename(dir, dir+".moved"); err != nil {
			t.Fatal(err)
		}
		link(t, filepath.Join(plugin, "skills"), dir)
	})
	request := of(model.Claude)
	request.Plugins = []PluginRoot{{"p", plugin}}
	_, err := r.RemoveAt(filepath.Join(dir, "foo", "SKILL.md"), request)
	if err == nil || wireCode(err) != model.CodeManagedResource {
		t.Error(err)
	}
	if !there(skillFile(owned)) || !there(filepath.Join(dir+".moved", "foo", "SKILL.md")) {
		t.Error("nothing may be deleted")
	}
}

// ── across scopes ───────────────────────────────────────────────────────────

func noPlugins() []PluginRoot { return nil }

func claudeCopy(t *testing.T, name string) string {
	t.Helper()
	root := tempDir(t)
	writeSkill(t, slot(root, "claude", name), name)
	write(t, filepath.Join(root, "skills-lock.json"), lockOf("1", name))
	return root
}

func scopedRemover(root string, ids ...model.AgentType) ScopeRemoval {
	return ScopeRemoval{Remover: removerFor(root), Agents: ids}
}

func outcomes(out CrossScopeRemoval) string {
	list := []string{out.Outcome}
	for _, row := range out.Scopes {
		if (row.Outcome == "") != (row.Err != nil) {
			return "a row must hold an outcome or an error"
		}
		list = append(list, row.Outcome)
	}
	return strings.Join(list, " ")
}

func TestAcrossScopesRemovesEach(t *testing.T) {
	isolate(t)
	a, b := claudeCopy(t, "x"), claudeCopy(t, "x")
	for _, dryRun := range []bool{true, false} {
		got, err := RemoveAcrossScopes("x", []ScopeRemoval{scopedRemover(a, model.Claude), scopedRemover(b, model.Claude)}, dryRun, noPlugins)
		want := "removed removed removed"
		if dryRun {
			want = "preview preview preview"
		}
		if err != nil || outcomes(got) != want || got.Scopes[1].Scope.ProjectRoot != b {
			t.Errorf("%+v %v", got, err)
		}
		if there(slot(a, "claude", "x")) != dryRun || there(slot(b, "claude", "x")) != dryRun {
			t.Errorf("dry=%t: %s%s", dryRun, tree(t, a), tree(t, b))
		}
	}
	got, err := RemoveAcrossScopes("x", []ScopeRemoval{scopedRemover(a, model.Claude), scopedRemover(b, model.Claude)}, false, noPlugins)
	if err != nil || outcomes(got) != "absent absent absent" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestAcrossScopesStopsAtTheFirstPartial(t *testing.T) {
	isolate(t)
	a, b := tempDir(t), claudeCopy(t, "shared-skill")
	held(t, a, "shared-skill", "claude", "agents")
	got, err := RemoveAcrossScopes("shared-skill",
		[]ScopeRemoval{scopedRemover(a, model.Claude, model.Cursor), scopedRemover(b, model.Claude)}, false, noPlugins)
	if err != nil || outcomes(got) != "partial partial" || !slices.Contains(got.Holders.All, "opencode") {
		t.Errorf("%+v %v", got, err)
	}
	if !there(slot(b, "claude", "shared-skill")) {
		t.Error("the run must stop before the second scope")
	}
}

func TestAcrossScopesRefusal(t *testing.T) {
	isolate(t)
	empty := tempDir(t)
	refusing := scopedRemover(tempDir(t), model.Zed)
	if refusing.Remover.holdsSkills(model.Zed) {
		t.Fatal("zed must have no project skills")
	}
	_, err := RemoveAcrossScopes("x", []ScopeRemoval{scopedRemover(empty, model.Claude), refusing}, false, noPlugins)
	if err == nil || wireCode(err) != model.CodeUnsupportedOperation {
		t.Errorf("before any write the refusal is the answer: %v", err)
	}
	copied := claudeCopy(t, "x")
	got, err := RemoveAcrossScopes("x", []ScopeRemoval{scopedRemover(copied, model.Claude), refusing}, false, noPlugins)
	if err != nil || outcomes(got) != "partial removed " || there(slot(copied, "claude", "x")) {
		t.Errorf("%+v %v", got, err)
	}
	// Dropping a lock entry alone is a write too.
	locked := tempDir(t)
	write(t, filepath.Join(locked, "skills-lock.json"), lockOf("1", "foo"))
	got, err = RemoveAcrossScopes("foo", []ScopeRemoval{scopedRemover(locked, model.Claude), refusing}, false, noPlugins)
	if err != nil || outcomes(got) != "partial absent " || strings.Contains(content(t, filepath.Join(locked, "skills-lock.json")), "foo") {
		t.Errorf("%+v %v", got, err)
	}
	for _, targets := range [][]ScopeRemoval{nil, {scopedRemover(empty)}} {
		if _, err := RemoveAcrossScopes("x", targets, false, noPlugins); err == nil || wireCode(err) != model.CodeInvalidConfig {
			t.Error(err)
		}
	}
}

func TestAcrossScopesPreviewStopsWhereTheCommitWould(t *testing.T) {
	isolate(t)
	a, b := tempDir(t), claudeCopy(t, "notebooklm")
	sharedFixture(t, a)
	refusing := scopedRemover(a, model.Claude, model.OpenCode)
	before := tree(t, a) + tree(t, b)
	got, err := RemoveAcrossScopes("notebooklm", []ScopeRemoval{scopedRemover(b, model.Claude), refusing, scopedRemover(b, model.Claude)}, true, noPlugins)
	if err != nil || got.Outcome != removalPartial || len(got.Scopes) != 2 || got.Scopes[0].Outcome != removalPreview || got.Scopes[1].Err != nil {
		t.Errorf("%+v %v", got, err)
	}
	got, err = RemoveAcrossScopes("notebooklm", []ScopeRemoval{refusing, scopedRemover(b, model.Claude)}, true, noPlugins)
	if err != nil || got.Outcome != removalKept || len(got.Scopes) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	if tree(t, a)+tree(t, b) != before {
		t.Error("a dry run changed the disk")
	}
}
