package update

import (
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func isolated(t *testing.T) model.WriteScope {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	return model.WriteScope{ProjectRoot: t.TempDir()}
}

func track(t *testing.T, scope model.WriteScope, change func(*lock.LocalEntry)) {
	t.Helper()
	path, ref := "s/SKILL.md", "main"
	entry := lock.LocalEntry{Source: "owner/repo", SourceType: "github", Ref: &ref, SkillPath: &path, ComputedHash: "h"}
	if change != nil {
		change(&entry)
	}
	err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) { f.Skills["old-skill"] = entry })
	if err != nil {
		t.Fatal(err)
	}
}

// Every coordinate binds, so a repoint during the fetch is refused.
func TestCoordinatesRefuseARepointedEntry(t *testing.T) {
	for name, change := range map[string]func(*lock.LocalEntry){
		"source": func(e *lock.LocalEntry) { e.Source = "someone-else/repo" },
		"ref":    func(e *lock.LocalEntry) { e.Ref = nil },
		"path":   func(e *lock.LocalEntry) { moved := "moved/SKILL.md"; e.SkillPath = &moved },
	} {
		t.Run(name, func(t *testing.T) {
			scope := isolated(t)
			track(t, scope, nil)
			before, ok := captureCoordinates("old-skill", scope)
			if !ok || before.Unchanged("old-skill", scope) != nil {
				t.Fatal("an untouched entry must pass")
			}
			track(t, scope, change)
			if before.Unchanged("old-skill", scope) == nil {
				t.Error("a changed entry passed")
			}
		})
	}
}

// A URL-less gitlab entry may be self-hosted: refused rather than guessed.
func TestPlanRenameRefusesAnUnprovenHost(t *testing.T) {
	scope := isolated(t)
	track(t, scope, func(e *lock.LocalEntry) { e.SourceType = "gitlab" })
	if _, err := PlanRename("old-skill", "new-skill", scope); err == nil ||
		!strings.Contains(err.Error(), "does not name a host") {
		t.Fatal(err)
	}
	err := lock.ModifyGlobal(func(f *lock.GlobalFile) {
		f.Skills["old-skill"] = lock.GlobalEntry{Source: "o/r", SourceType: "github", SkillPath: new(string)}
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := PlanRename("old-skill", "new-skill", model.WriteScope{})
	if err != nil || got.url != "https://github.com/o/r.git" {
		t.Fatal(got, err)
	}
}
