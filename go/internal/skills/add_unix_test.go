//go:build unix

package skills_test

import (
	"syscall"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skills"
)

// A Master folder without its SKILL.md would refuse every later add of the name.
func TestAddRetriesAfterAFailedWrite(t *testing.T) {
	m, _ := project(t)
	if _, err := m.Add(model.Claude, model.Skill{Name: "first"}); err != nil {
		t.Fatal(err)
	}
	add := func(umask int) (skills.Installed, error) {
		defer syscall.Umask(syscall.Umask(umask))
		return m.Add(model.Claude, model.Skill{Name: "demo"})
	}
	if _, err := add(0o222); err == nil { // the new folder takes no file
		t.Skip("running as root")
	}
	if _, err := add(0o022); err != nil {
		t.Fatal(err)
	}
	named(t, m, "demo")
}
