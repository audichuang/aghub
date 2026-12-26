package update

// The sync half of crates/skill-update/src/sources.rs and the two-scope fetch
// tests of crates/cli/src/commands/source.rs.

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func TestPlanSyncRefs(t *testing.T) {
	scope := isolated(t)
	remote(t, map[string]string{"skills/alpha": manifestOf("alpha", "a")})
	plan := func(explicit *string) (*Plan, error) {
		p, err := gitDeps(t, nil).PlanSync(fixtureURL, scope, explicit)
		if p != nil {
			t.Cleanup(p.Tree.Remove)
		}
		return p, err
	}
	// A source new to the scope records the default branch's name.
	if p, err := plan(nil); err != nil || p.Ref == nil || *p.Ref != "main" {
		t.Fatal(p, err)
	}
	// One recorded ref, here the default branch itself, is kept as it is.
	lockRemote(t, scope, "alpha", "skills/alpha/SKILL.md")
	pin := func(name string, ref *string, sourceType string) {
		err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
			e := f.Skills["alpha"]
			e.Ref, e.SourceType = ref, sourceType
			f.Skills[name] = e
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	pin("alpha", nil, "git")
	if p, err := plan(nil); err != nil || p.Ref != nil {
		t.Fatal(p, err)
	}
	// Two refs cannot be served by one tree, unless one is named.
	other := "v1"
	pin("beta", &other, "git")
	var multiple *MultipleRefs
	if _, err := plan(nil); !errors.As(err, &multiple) || len(multiple.Refs) != 2 || multiple.Refs[0] != nil {
		t.Fatal(err)
	}
	main := "main"
	if p, err := plan(&main); err != nil || *p.Ref != "main" {
		t.Fatal(p, err)
	}
	// An unfetchable source is refused before the refs are counted.
	pin("alpha", nil, "local")
	pin("beta", &other, "local")
	var refused *Refusal
	if _, err := plan(nil); !errors.As(err, &refused) || refused.Reason != ReasonLocal {
		t.Fatal(err)
	}
}

func TestDifferFetchesOncePerRepositoryAndRef(t *testing.T) {
	locked := isolated(t)
	bare := model.WriteScope{ProjectRoot: filepath.Join(t.TempDir())}
	remote(t, map[string]string{"skills/alpha": manifestOf("alpha", "a")})
	lockRemote(t, locked, "alpha", "skills/alpha/SKILL.md")
	fetches := 0
	deps := gitDeps(t, nil)
	inner := deps.NewRepository
	deps.NewRepository = func() *Repository { fetches++; return inner() }
	differ := &Differ{Deps: deps}
	defer differ.Close()
	ref := "main"
	// Two spellings of one repository at one ref: one scope's lock records the
	// URL, the other falls back to the argument.
	for _, scope := range []model.WriteScope{locked, bare} {
		if _, rows, err := differ.Source(fixtureURL, &ref, scope); err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
	}
	if fetches != 1 {
		t.Error(fetches, "fetches")
	}
}
