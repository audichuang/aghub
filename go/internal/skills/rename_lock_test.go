package skills_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

func lockWith(t *testing.T, root string, names ...string) string {
	t.Helper()
	path := filepath.Join(root, "skills-lock.json")
	entries := ""
	for i, name := range names {
		if i > 0 {
			entries += ","
		}
		entries += `"` + name + `":{"source":"o/r","sourceType":"github","computedHash":"aa","own":1}`
	}
	put(t, path, `{"version":1,"skills":{`+entries+`}}`)
	return path
}

func named(t *testing.T, m skills.Mutation, name string) model.Skill {
	t.Helper()
	found, err := m.Load(model.Claude)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range found {
		if s.Name == name {
			return s
		}
	}
	t.Fatal(name, " is not listed: ", found)
	return model.Skill{}
}

func locked(m skills.Mutation, name string) bool {
	_, ok := skills.LockOwner(name, m.Scope)
	return ok
}

// Rust answers RESOURCE_EXISTS to a new name of the same slug, and leaves the
// lock entry of any rename under the old name.
func TestRenameCarriesTheLockEntry(t *testing.T) {
	m, root := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "My Skill"}); err != nil {
		t.Fatal(err)
	}
	path := lockWith(t, root, "My Skill")
	for _, step := range [][2]string{{"My Skill", "my-skill"}, {"my-skill", "Other Name"}} {
		if _, err := m.Update(model.Claude, named(t, m, step[0]), skills.Patch{Name: &step[1]}, noRoots); err != nil {
			t.Fatal(step, err)
		}
		if locked(m, step[0]) || !locked(m, step[1]) {
			t.Fatal(step, read(t, path))
		}
	}
	named(t, m, "Other Name")
	if !exists(filepath.Join(root, ".aghub", "other-name", "SKILL.md")) || read(t, path) == "" {
		t.Fatal("the master did not move")
	}
}

// The agent's relative link has to work from the project as it is spelled. Rust
// mixes the resolved path in, and the renamed skill vanishes from every list.
func TestRenameInAProjectReachedThroughALink(t *testing.T) {
	m, root := project(t)
	// Deeper than the link, so that the wrong number of ".." cannot work by luck.
	real := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("cannot make a symlink: ", err)
	}
	m.Scope.ProjectRoot = link
	m.Load = func(agent model.AgentType) ([]model.Skill, error) {
		r, err := load.Load(agents.Get(agent), link, model.ProjectOnly, m.Log)
		return r.Skills, err
	}
	if _, err := m.Add(model.Claude, model.Skill{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update(model.Claude, named(t, m, "demo"), skills.Patch{Name: ptr("Other Name")}, noRoots); err != nil {
		t.Fatal(err)
	}
	named(t, m, "Other Name")
}

// A private copy is not what the entry of the same name is about.
func TestRenameOfACopyLeavesTheLockEntry(t *testing.T) {
	m, root := project(t)
	put(t, filepath.Join(root, ".aghub", "demo", "SKILL.md"), "---\nname: demo\ndescription: d\n---\n")
	put(t, filepath.Join(root, ".claude", "skills", "demo", "SKILL.md"), "---\nname: demo\ndescription: own\n---\n")
	path := lockWith(t, root, "demo")
	before := read(t, path)
	if _, err := m.Update(model.Claude, named(t, m, "demo"), skills.Patch{Name: ptr("mine")}, noRoots); err != nil {
		t.Fatal(err)
	}
	if read(t, path) != before {
		t.Fatal(read(t, path))
	}
}

// Until SKILL.md is written the skill has its old name, so the entry must too.
func TestRenameLockWhenTheWriteFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	m, root := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	path := lockWith(t, root, "demo")
	current := named(t, m, "demo")
	marker := filepath.Join(root, ".aghub", "demo", "SKILL.md")
	if err := os.Chmod(marker, 0o444); err != nil {
		t.Fatal(err)
	}
	// Windows cannot delete a read-only file when the test cleans up.
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, ".aghub", "mine", "SKILL.md"), 0o644) })
	if _, err := m.Update(model.Claude, current, skills.Patch{Name: ptr("mine")}, noRoots); err == nil {
		t.Fatal("the write of a read-only SKILL.md succeeded")
	}
	if !exists(filepath.Join(root, ".aghub", "mine", "SKILL.md")) {
		t.Fatal("the failure came before the folder moved")
	}
	if !locked(m, "demo") || locked(m, "mine") || strings.Contains(read(t, path), "upstreamName") {
		t.Fatal(read(t, path))
	}
}

// The source's name is kept while the two differ.
func TestRenameRecordsTheSourceName(t *testing.T) {
	m, root := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "My Skill"}); err != nil {
		t.Fatal(err)
	}
	lockWith(t, root, "My Skill")
	for _, step := range [][3]string{{"My Skill", "my-skill", "My Skill"}, {"my-skill", "Other", "My Skill"}, {"Other", "My Skill", ""}} {
		if _, err := m.Update(model.Claude, named(t, m, step[0]), skills.Patch{Name: &step[1]}, noRoots); err != nil {
			t.Fatal(step, err)
		}
		if got := skills.UpstreamName(step[1], m.Scope); got != step[2] {
			t.Fatal(step, got)
		}
	}
}

// A rename that fails after the entry moved puts it back, and one onto a name
// the lock already has keeps both entries.
func TestRenameLockOnFailure(t *testing.T) {
	m, root := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	path := lockWith(t, root, "demo")
	put(t, filepath.Join(root, ".aghub", "taken", "other"), "in the way")
	if _, err := m.Update(model.Claude, named(t, m, "demo"), skills.Patch{Name: ptr("taken")}, noRoots); code(err) != string(model.CodeResourceExists) {
		t.Fatal(err)
	}
	if !locked(m, "demo") || locked(m, "taken") {
		t.Fatal(read(t, path))
	}

	lockWith(t, root, "demo", "ghost")
	if _, err := m.Update(model.Claude, named(t, m, "demo"), skills.Patch{Name: ptr("ghost")}, noRoots); err != nil {
		t.Fatal(err)
	}
	if !locked(m, "demo") || !locked(m, "ghost") {
		t.Fatal(read(t, path))
	}
	if _, err := os.Lstat(filepath.Join(root, ".aghub", "ghost")); err != nil {
		t.Fatal(err)
	}
}
