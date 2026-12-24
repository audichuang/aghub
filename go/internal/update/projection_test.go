package update

// Ports of the tests of crates/skill-update/src/projection.rs. Its two
// read-order tests have no counterpart: here the projections take a lock that
// is already read.

import (
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func TestOfflineReachesTheSweep(t *testing.T) {
	scope := isolated(t)
	installed := filepath.Join(scope.ProjectRoot, ".claude", "skills", "locked")
	writeFile(t, filepath.Join(installed, "SKILL.md"), manifestOf("locked", "d"))
	l := lock.ReadLocal(scope.ProjectRoot)
	l.Skills["locked"] = lock.LocalEntry{Source: "owner/repo", SourceType: "github", ComputedHash: "stale"}
	want, err := skill.FolderHash(installed)
	if err != nil {
		t.Fatal(err)
	}
	if got := (Deps{}).ProjectEntries(false, scope.ProjectRoot, l)[0].LocalHash; got != want {
		t.Errorf("online hashed %q, not %q", got, want)
	}
	if got := (Deps{}).ProjectEntries(true, scope.ProjectRoot, l)[0].LocalHash; got != "" {
		t.Error("offline hashed", got)
	}
}

func TestAURLlessGitlabEntryIsAmbiguous(t *testing.T) {
	scope := isolated(t)
	url := "https://gitlab.com/group/repo.git"
	l := lock.ReadLocal(scope.ProjectRoot)
	l.Skills["bare"] = lock.LocalEntry{Source: "group/repo", SourceType: "gitlab"}
	l.Skills["gh"] = lock.LocalEntry{Source: "group/repo", SourceType: "github"}
	l.Skills["recorded"] = lock.LocalEntry{Source: "group/repo", SourceType: "gitlab", SourceURL: &url}
	g := lock.ReadGlobal()
	g.Skills["bare"] = lock.GlobalEntry{Source: "group/repo", SourceType: "gitlab"}
	g.Skills["recorded"] = lock.GlobalEntry{Source: "group/repo", SourceType: "gitlab", SourceURL: url}
	global, _ := Deps{}.GlobalEntries(true, g)
	for _, entries := range [][]Entry{(Deps{}).ProjectEntries(true, scope.ProjectRoot, l), global} {
		for _, e := range entries {
			if e.AmbiguousHost != (e.Name == "bare") {
				t.Errorf("%s: ambiguous %v", e.Name, e.AmbiguousHost)
			}
		}
	}
}

// Ports of the path and precheck tests of crates/core/src/skills/update.rs.
func TestPrecheck(t *testing.T) {
	for _, c := range []struct{ kind, source, want string }{
		{"local", "/home/u/my-skill", ReasonLocal},
		{"LOCAL", "anything", ReasonLocal},
		{"github", "git@github.com:owner/repo.git", ReasonSSH},
		{"git", "ssh://git@github.com/owner/repo", ReasonSSH},
		{"git", "file:///home/u/repo", ReasonLocal},
		{"github", "http://example.com/o/r", ReasonUnsupportedScheme},
		{"github", "git://h/o/r", ReasonUnsupportedScheme},
		{"github", "ftp://h/x", ReasonUnsupportedScheme},
		{"github", "https://github.com/o/r", ""},
		{"github", "owner/repo", ""},
		{"github", "github.com/owner/repo", ""},
	} {
		if got := precheck(c.kind, c.source); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.kind, c.source, got, c.want)
		}
	}
}
