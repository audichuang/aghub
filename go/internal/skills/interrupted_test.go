package skills_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Every other way a Master is made, stopped just before it is in place: nothing
// is there under its name, and the same command then finishes.
func TestInterruptedMastersCanBeMadeAgain(t *testing.T) {
	text := "---\nname: big\ndescription: d\n---\n"
	claude, other, about := []model.AgentType{model.Claude}, "other", "d"
	for _, c := range []struct {
		name, master string
		make         func(m skills.Mutation, source string) error
	}{
		{"manual add", "big", func(m skills.Mutation, _ string) error {
			_, err := m.Add(model.Claude, model.Skill{Name: "big", Description: &about})
			return err
		}},
		{"install", "big", func(m skills.Mutation, source string) error {
			_, err := m.InstallLocal(source, claude, nil)
			return err
		}},
		{"renamed install", "other", func(m skills.Mutation, source string) error {
			_, err := m.InstallLocal(source, claude, &other)
			return err
		}},
		{"repair adopting a shared copy", "shared", func(m skills.Mutation, _ string) error {
			_, err := m.Repair(nil, false)
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, root := project(t)
			source, master := filepath.Join(t.TempDir(), "big"), filepath.Join(root, ".aghub", c.master, "SKILL.md")
			put(t, filepath.Join(source, "SKILL.md"), text)
			if c.master == "shared" {
				put(t, filepath.Join(root, ".agents", "skills", "shared", "SKILL.md"), "---\nname: shared\ndescription: d\n---\n")
				put(t, filepath.Join(root, "skills-lock.json"), `{"version":1,"skills":{"shared":{"source":"o/r","sourceType":"github","computedHash":"x"}}}`)
			}
			skills.StopBeforeMaster(true)
			t.Cleanup(func() { skills.StopBeforeMaster(false) })
			stopped := func() (stopped bool) {
				defer func() { stopped = recover() != nil }()
				_ = c.make(m, source)
				return
			}()
			skills.StopBeforeMaster(false)
			if !stopped || exists(filepath.Dir(master)) {
				t.Fatalf("stopped %t, Master there %t", stopped, exists(filepath.Dir(master)))
			}
			if err := c.make(m, source); err != nil || !exists(master) {
				t.Fatal("the retry:", err)
			}
		})
	}
}

// Killed after the Master was in place, before its lock entry.
func TestRenamedInstallTakesOverItsOwnMaster(t *testing.T) {
	m, root := project(t)
	source, other := filepath.Join(t.TempDir(), "big"), "other"
	put(t, filepath.Join(source, "SKILL.md"), "---\nname: big\ndescription: d\n---\n")
	install := func() error {
		_, err := m.InstallLocal(source, []model.AgentType{model.Claude}, &other)
		return err
	}
	taken := func(err error) bool {
		var known *model.Error
		return errors.As(err, &known) && known.Code == model.CodeResourceExists
	}
	if err := install(); err != nil {
		t.Fatal(err)
	}
	if err := install(); !taken(err) {
		t.Fatal("a finished install stays taken:", err)
	}
	if err := os.Remove(filepath.Join(root, "skills-lock.json")); err != nil {
		t.Fatal(err)
	}
	if err := install(); err != nil {
		t.Fatal("the retry:", err)
	}
	put(t, filepath.Join(root, ".aghub", "other", "SKILL.md"), "---\nname: other\ndescription: mine\n---\n")
	if err := os.Remove(filepath.Join(root, "skills-lock.json")); err != nil {
		t.Fatal(err)
	}
	if err := install(); !taken(err) {
		t.Fatal("another Master of that name was taken over:", err)
	}
}
