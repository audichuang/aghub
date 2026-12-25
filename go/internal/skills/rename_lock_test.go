package skills_test

import (
	"os"
	"path/filepath"
	"testing"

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
