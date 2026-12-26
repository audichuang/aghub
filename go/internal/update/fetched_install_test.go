package update

// Ports of the tests of crates/skill-update/src/fetched_install.rs.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func TestParseAgentsKeepsOrderAndDuplicates(t *testing.T) {
	ids := []string{"opencode", "claude", "opencode"}
	got, err := ParseAgents(ids)
	if err != nil || !slices.Equal(got.IDs, ids) ||
		!slices.Equal(got.Types, []model.AgentType{"opencode", "claude", "opencode"}) {
		t.Fatal(got, err)
	}
}

func TestParseAgentsRejectsEveryRequestedAgent(t *testing.T) {
	_, err := ParseAgents([]string{"claude", "nope"})
	var rejected *AgentRejection
	if !errors.As(err, &rejected) {
		t.Fatal(err)
	}
	const other = "Another requested agent is invalid; nothing was written"
	if got := rejected.Rows([]string{""}); !slices.Equal(got, []InstallRow{{Agent: "claude", Error: other}, {Agent: "nope", Error: "Unknown agent 'nope'"}}) {
		t.Error(got)
	}
	// Label-major.
	got := rejected.Rows([]string{"a", "b"})
	if len(got) != 4 || got[1].Name != "a" || got[1].Agent != "nope" || got[2].Name != "b" || got[2].Agent != "claude" {
		t.Error(got)
	}
}

func TestInstallLockSource(t *testing.T) {
	resolved, err := git.ResolveRemoteSource("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	ref := "dev"
	got := installLockSource(resolved, &ref)
	if got.Source != resolved.LockSource() || got.SourceType != string(resolved.SourceType) ||
		got.SourceURL != resolved.SourceURL || got.Ref == nil || *got.Ref != "dev" || installLockSource(resolved, nil).Ref != nil {
		t.Errorf("%+v", got)
	}
}

func TestPlanClaimInstall(t *testing.T) {
	main, develop := "main", "develop"
	// cohort writes one entry of the source, pinned to ref.
	cohort := func(scope model.WriteScope, ref *string) {
		url, path := "https://github.com/o/r", "other/SKILL.md"
		err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
			f.Skills["other"] = lock.LocalEntry{Source: "o/r", SourceType: "github", SourceURL: &url, Ref: ref,
				SkillPath: &path, ComputedHash: "h"}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	claim := func(scope model.WriteScope, requested *string, paths ...string) (*PreparedInstall, string, error) {
		return PlanClaimInstall(ClaimInstall{URL: "https://github.com/o/r", Scope: scope, RequestedBranch: requested,
			CurrentBranch: "develop", SkillPaths: paths})
	}

	t.Run("refuses a cohort the scan did not fetch, before the paths", func(t *testing.T) {
		scope := isolated(t)
		cohort(scope, &main)
		for _, path := range []string{"a", "/abs"} {
			if _, got, err := claim(scope, nil, path); !errors.Is(err, ErrCohortMismatch) || got != "main" {
				t.Error(path, got, err)
			}
		}
		if _, _, err := claim(isolated(t), nil, "/abs"); !errors.Is(err, ErrInstallPath) {
			t.Error(err)
		}
	})
	t.Run("keeps a cohort of the default branch", func(t *testing.T) {
		scope := isolated(t)
		cohort(scope, nil)
		p, _, err := claim(scope, nil, "a")
		if err != nil || p.source.Ref != nil || p.recheck == nil || p.recheck() != nil {
			t.Fatal(p, err)
		}
		// A repin before the write is refused.
		cohort(scope, &main)
		if p.recheck() == nil {
			t.Error("a repinned cohort passed")
		}
	})
	t.Run("an explicit branch is not re-checked", func(t *testing.T) {
		p, _, err := claim(isolated(t), &develop, "skills/a", "b")
		if err != nil || p.recheck != nil || *p.source.Ref != "develop" || len(p.items) != 2 ||
			p.items[0] != (installItem{"skills/a", "skills/a/SKILL.md"}) {
			t.Fatal(p, err)
		}
	})
	t.Run("no cohort takes the scanned branch", func(t *testing.T) {
		p, _, err := claim(isolated(t), nil, "a")
		if err != nil || *p.source.Ref != "develop" {
			t.Fatal(p, err)
		}
	})
}

func TestRemoteInstall(t *testing.T) {
	scope := isolated(t)
	remote(t, map[string]string{"skills/alpha": manifestOf("alpha", "a"), "skills/beta": manifestOf("beta", "b")})
	agents, err := ParseAgents([]string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := gitDeps(t, nil).FetchRemoteInstall(fixtureURL, scope, []string{"alpha"}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Tree.Remove()
	rows := p.Install(mutation(scope), agents, func(err error) string { return err.Error() })
	if !slices.Equal(rows, []InstallRow{{Name: "alpha", Agent: "claude"}}) {
		t.Fatal(rows)
	}
	if _, err := os.Stat(filepath.Join(scope.ProjectRoot, ".claude", "skills", "alpha", "SKILL.md")); err != nil {
		t.Error(err)
	}
	if e := lock.ReadLocal(scope.ProjectRoot).Skills["alpha"]; e.Ref == nil || *e.Ref != "main" {
		t.Error(e.Ref)
	}
}
