package skills_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Project scope throughout: it needs no real home on any platform.
func project(t *testing.T) (skills.Mutation, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	root := t.TempDir()
	log := output.Log{}
	return skills.Mutation{
		Scope: model.WriteScope{ProjectRoot: root}, Log: log, Probe: func(model.AgentType) {},
		Load: func(agent model.AgentType) ([]model.Skill, error) {
			r, err := load.Load(agents.Get(agent), root, model.ProjectOnly, log)
			return r.Skills, err
		},
	}, root
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func code(err error) string {
	if e, ok := err.(*model.Error); ok {
		return string(e.Code)
	}
	return ""
}

func noRoots() []skills.PluginRoot { return nil }

func ptr(s string) *string { return &s }

func TestAdd(t *testing.T) {
	m, root := project(t)
	wanted := model.Skill{Name: "demo", Description: ptr("a: colon\nand a line"), Version: ptr("1.0"), Tools: []string{}}
	added, err := m.Add(model.Claude, wanted)
	if err != nil || added.AlreadyInstalled {
		t.Fatal(added, err)
	}
	md := filepath.Join(root, ".aghub", "demo", "SKILL.md")
	want := "---\ndescription: 'a: colon and a line'\nname: demo\nversion: '1.0'\n---\n\n# demo\n\n"
	if got := read(t, md); got != want {
		t.Errorf("master = %q", got)
	}
	slot := filepath.Join(root, ".claude", "skills", "demo")
	if info, err := os.Lstat(slot); err != nil || info.IsDir() || read(t, filepath.Join(slot, "SKILL.md")) != want {
		t.Fatal("the slot is not a link to the master:", err)
	}

	again, err := m.Add(model.Claude, wanted)
	if err != nil || !again.AlreadyInstalled || read(t, md) != want {
		t.Error("a re-add must write nothing:", again, err)
	}
	_, err = m.Add(model.Claude, model.Skill{Name: "demo", Description: ptr("other")})
	if code(err) != string(model.CodeResourceExists) || read(t, md) != want {
		t.Error("another text must be refused:", err)
	}
}

func TestAddNeverClobbers(t *testing.T) {
	m, root := project(t)
	foreign := filepath.Join(root, ".claude", "skills", "taken", "notes.txt")
	put(t, foreign, "mine")
	if _, err := m.Add(model.Claude, model.Skill{Name: "taken"}); code(err) != string(model.CodeResourceExists) {
		t.Fatal(err)
	}
	if read(t, foreign) != "mine" {
		t.Error("the foreign folder changed")
	}

	master := filepath.Join(root, ".aghub", "kept", "SKILL.md")
	put(t, master, "---\nname: kept\ndescription: old\n---\nOld content.\n")
	if _, err := m.Add(model.Claude, model.Skill{Name: "kept", Description: ptr("new")}); code(err) != string(model.CodeResourceExists) {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, master), "Old content.") {
		t.Error("an existing master was overwritten")
	}
}

func TestUpdate(t *testing.T) {
	m, root := project(t)
	md := filepath.Join(root, ".claude", "skills", "demo", "SKILL.md")
	put(t, md, "---\nname: demo\ndescription: d\nlicense: MIT\nallowed-tools: Read\n---\n\nbody\n")
	current := func() model.Skill {
		found, err := m.Load(model.Claude)
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}
		return found[0]
	}

	owned := func() []skills.PluginRoot { return []skills.PluginRoot{{Plugin: "p", Path: filepath.Dir(md)}} }
	before := read(t, md)
	if _, err := m.Update(model.Claude, current(), skills.Patch{Description: ptr("after")}, owned); code(err) != string(model.CodeManagedResource) {
		t.Fatal("a plugin's skill was updated:", err)
	}
	if read(t, md) != before {
		t.Fatal("a refused update wrote")
	}

	// No known plugin refuses nothing, and an absent field keeps its value.
	updated, err := m.Update(model.Claude, current(), skills.Patch{Description: ptr("after")}, noRoots)
	if err != nil || !slices.Equal(updated.Tools, []string{"Read"}) {
		t.Fatal(updated, err)
	}
	for _, want := range []string{"description: after", "license: MIT", "allowed-tools: Read", "body"} {
		if !strings.Contains(read(t, md), want) {
			t.Errorf("lost %q in %q", want, read(t, md))
		}
	}
	blank := []string{" ", ""}
	if _, err := m.Update(model.Claude, current(), skills.Patch{Tools: &blank}, noRoots); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, md), "allowed-tools") {
		t.Error("blank tools must clear the list")
	}
}

// The lock write is the last step: its failure must take the Master and the
// link back out and leave the lock as it was.
func TestInstallLocalRollsBackAfterTheCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	m, root := project(t)
	source := filepath.Join(t.TempDir(), "pk")
	put(t, filepath.Join(source, "SKILL.md"), "---\nname: pk\ndescription: d\n---\nbody\n")
	// The store and the slot exist, so only the lock needs a new file in root.
	for _, dir := range []string{".aghub", ".claude/skills", ".agents"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lockFile := filepath.Join(root, "skills-lock.json")
	put(t, lockFile, "{\"version\":1,\"skills\":{}}\n")
	// What refuses the lock's rename: its directory's mode on unix, the file's
	// read-only attribute on Windows.
	sealed, mode := root, os.FileMode(0o555)
	if runtime.GOOS == "windows" {
		sealed, mode = lockFile, 0o444
	}
	if err := os.Chmod(sealed, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sealed, 0o755) })

	_, err := m.InstallLocal(source, []model.AgentType{model.Claude}, nil)
	if code(err) != string(model.CodeSkillLock) {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, ".aghub", "pk")) || exists(filepath.Join(root, ".claude", "skills", "pk")) {
		t.Error("the install was not rolled back")
	}
	if read(t, lockFile) != "{\"version\":1,\"skills\":{}}\n" || !exists(filepath.Join(source, "SKILL.md")) {
		t.Error("the lock or the source changed")
	}
}

// A rollback unlinks a Referrer; it never deletes through it.
func TestRollbackKeepsAFoundMaster(t *testing.T) {
	m, root := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".claude", "skills")
	skills.Rollback("demo", m.Scope, []string{dir}, false)
	if exists(filepath.Join(dir, "demo")) || !exists(filepath.Join(root, ".aghub", "demo", "SKILL.md")) {
		t.Error("want the link gone and the master kept")
	}
}
