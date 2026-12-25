package cli

// Ports of the cross-scope skill copies in crates/core/src/transfer.rs. Only
// Rust's API can ask for one, so there is no command to compare with the oracle.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/update"
)

const (
	tokened     = "https://user:SECRET-TOKEN@git.example/acme/skills.git"
	placeholder = skill.EmptySkillsLockDigest
)

// scopes are the home, where a "" root lands, and two projects.
type scopes struct{ home, a, b string }

func carryEnv(t *testing.T) scopes {
	t.Helper()
	home, a := transferEnv(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	b := a + "-b"
	mkdir(t, b)
	return scopes{home, a, b}
}

func (s scopes) dir(root string) string {
	if root == "" {
		return s.home
	}
	return root
}

// held gives the scope at root a Master linked to Claude, and a lock entry for
// it unless owner is nil. An empty hash records the Master's own.
func (s scopes) held(t *testing.T, root, name string, owner *lock.LocalEntry) (master string) {
	t.Helper()
	master = linked(t, s.dir(root), name, ".claude/skills")
	if owner == nil {
		return master
	}
	e := *owner
	path := name + "/SKILL.md"
	e.SkillPath = &path
	if e.ComputedHash == "" {
		hash, err := skill.FolderHash(master)
		if err != nil {
			t.Fatal(err)
		}
		e.ComputedHash = hash
	}
	s.record(t, root, name, e)
	return master
}

func (s scopes) record(t *testing.T, root, name string, e lock.LocalEntry) {
	t.Helper()
	var err error
	if root == "" {
		g := lock.GlobalEntry{Source: e.Source, SourceType: e.SourceType, Ref: e.Ref, SkillPath: e.SkillPath, RefCommit: e.RefCommit}
		if e.SourceURL != nil {
			g.SourceURL = *e.SourceURL
		}
		if e.ComputedHash != placeholder {
			g.ContentHash = &e.ComputedHash
		}
		_, err = lock.AddSkill(name, g)
	} else {
		_, err = lock.AddLocalSkill(name, e, root)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func str(s string) *string { return &s }

func github(ref *string) *lock.LocalEntry {
	return &lock.LocalEntry{Source: "owner/repo", SourceType: "github", SourceURL: str("https://github.com/owner/repo.git"), Ref: ref}
}

// gitlab has no URL, as npx records any self-hosted GitLab too.
func gitlab() *lock.LocalEntry { return &lock.LocalEntry{Source: "o/r", SourceType: "gitlab"} }

// carry copies Claude's name from one scope to agent in another and returns the
// row's error.
func carry(t *testing.T, name, from, to string, agent model.AgentType) string {
	t.Helper()
	view, err := transferSkill(&Context{Stderr: &bytes.Buffer{}},
		manage.Locator{Target: manage.Target{Agent: model.Claude, Root: from}, Name: name},
		[]manage.Target{{Agent: agent, Root: to}})
	if err != nil {
		t.Fatal(err)
	}
	return rowError(view.Results[0])
}

func mustCarry(t *testing.T, name, from, to string, agents ...model.AgentType) {
	t.Helper()
	for _, agent := range agents {
		if msg := carry(t, name, from, to, agent); msg != "" {
			t.Fatalf("%s to %s: %s", name, agent, msg)
		}
	}
}

func TestCarryLocksBothScopesInEitherDirection(t *testing.T) {
	for _, toGlobal := range []bool{false, true} {
		for _, aliased := range []bool{false, true} {
			s := carryEnv(t)
			root := s.a
			if aliased {
				root = s.a + "-alias"
				symlink(t, s.a, root)
			}
			if toGlobal {
				entry := github(str("main"))
				entry.SourceURL = nil
				s.held(t, s.a, "owned", entry)
				mustCarry(t, "owned", root, "", model.Cursor)
				// The URL a fetched install records, or one repo reads as two owners.
				if e := lock.GetSkill("owned"); e == nil || e.SourceType != "github" || e.SourceURL != "https://github.com/owner/repo.git" {
					t.Errorf("aliased %v: %+v", aliased, e)
				}
				continue
			}
			s.held(t, "", "owned", github(str("main")))
			mustCarry(t, "owned", "", root, model.Cursor)
			if e, ok := lock.ReadLocal(s.a).Skills["owned"]; !ok || e.SourceType != "github" || e.SourceURL != nil {
				t.Errorf("aliased %v: %+v", aliased, e)
			}
		}
	}
}

// Two spellings of one root are one scope: a regrant, not a carry.
func TestCarryBetweenSpellingsOfOneRootIsARegrant(t *testing.T) {
	s := carryEnv(t)
	alias := s.a + "-alias"
	symlink(t, s.a, alias)
	s.held(t, s.a, "gl", gitlab())
	before := read(filepath.Join(s.a, "skills-lock.json"))
	mustCarry(t, "gl", alias, s.a, model.Cursor)
	if read(filepath.Join(s.a, "skills-lock.json")) != before {
		t.Error("the lock changed")
	}
}

func TestCarryUntrackedRecordsTheMasterNotTheReferrer(t *testing.T) {
	s := carryEnv(t)
	master := s.held(t, "", "loose", nil)
	mustCarry(t, "loose", "", s.a, model.Cursor)
	want, err := paths.Canonicalize(master) // Rust's canonicalize: \\?\ on Windows
	if err != nil {
		t.Fatal(err)
	}
	if e := lock.ReadLocal(s.a).Skills["loose"]; e.SourceType != "local" || e.Source != want {
		t.Errorf("%+v, want %s", e, want)
	}
}

func TestCarryCanBeRetriedAndRegranted(t *testing.T) {
	for _, owner := range []*lock.LocalEntry{{Source: "owner/repo", SourceType: "github"}, gitlab()} {
		for _, pycache := range []bool{false, true} {
			s := carryEnv(t)
			master := s.held(t, s.a, "py", nil)
			if pycache {
				seedPythonCache(t, master)
			}
			s.held(t, s.a+"-seed", "py", owner) // only to compute a hash
			e := lock.ReadLocal(s.a + "-seed").Skills["py"]
			s.record(t, s.a, "py", e)
			mustCarry(t, "py", s.a, s.b, model.Cursor, model.Cursor, model.Windsurf)
			copied := filepath.Join(s.b, ".aghub", "py")
			if gone(filepath.Join(copied, "SKILL.md")) || !gone(filepath.Join(copied, "scripts", "__pycache__")) ||
				!isLink(filepath.Join(s.b, ".windsurf", "skills", "py")) {
				t.Errorf("%s: wrong disk state", owner.SourceType)
			}
			// A host nobody recorded must not be guessed into a lock.
			if got := lock.ReadLocal(s.b).Skills["py"].SourceType; owner.SourceType == "github" && got != "github" ||
				owner.SourceType == "gitlab" && !gone(filepath.Join(s.b, "skills-lock.json")) {
				t.Errorf("%s: recorded %q", owner.SourceType, got)
			}
		}
	}
}

func TestCarryAmbiguousOwnerToGlobalIsUntracked(t *testing.T) {
	s := carryEnv(t)
	s.held(t, s.a, "gl", gitlab())
	mustCarry(t, "gl", s.a, "", model.Cursor)
	if gone(filepath.Join(s.home, ".aghub", "gl", "SKILL.md")) || lock.GetSkill("gl") != nil {
		t.Error("want an untracked copy")
	}
}

func TestCarryUntrackedRefusesATargetOwnedByAnotherSource(t *testing.T) {
	for _, theirs := range []*lock.LocalEntry{{Source: "other/x", SourceType: "github"}, gitlab()} {
		s := carryEnv(t)
		s.held(t, s.a, "gl", gitlab())
		md := filepath.Join(s.held(t, s.b, "gl", theirs), "SKILL.md")
		put(t, md, "---\nname: gl\ndescription: theirs\n---\n")
		before := read(md)
		msg := carry(t, "gl", s.a, s.b, model.Cursor)
		if !strings.Contains(msg, "already owned") || !gone(filepath.Join(s.b, ".cursor", "skills", "gl")) || read(md) != before {
			t.Errorf("%s: %q", theirs.SourceType, msg)
		}
	}
}

func TestCarryRefusesToSplitTheDestinationRefCohort(t *testing.T) {
	for _, tc := range []struct {
		carried *string
		pinned  []*string
		refusal string
	}{
		{str("main"), []*string{str("main")}, ""},
		{nil, []*string{nil}, ""},
		{str("dev"), []*string{str("main")}, "pinned to 'dev' at its source, but this source is pinned to 'main' in"},
		{str("main"), []*string{nil}, "pinned to 'main' at its source, but this source is pinned to 'the default branch' in"},
		{nil, []*string{str("v2"), nil, str("v1"), str("v2")}, "to 'the default branch' at its source, but this source is pinned to 'the default branch', 'v1', 'v2' in"},
	} {
		s := carryEnv(t)
		for i, ref := range tc.pinned {
			s.held(t, "", "sibling-"+string(rune('a'+i)), github(ref))
		}
		s.held(t, s.a, "owned", github(tc.carried))
		before := read(lock.GlobalPath())
		msg := carry(t, "owned", s.a, "", model.Cursor)
		if tc.refusal == "" {
			if e := lock.GetSkill("owned"); msg != "" || e == nil || (e.Ref == nil) != (tc.carried == nil) {
				t.Errorf("%q %+v", msg, e)
			}
			continue
		}
		if !strings.Contains(msg, tc.refusal) || !strings.HasSuffix(msg,
			"nothing was written. Run `source sync --ref` there to put its skills on one ref first") {
			t.Errorf("message: %q", msg)
		}
		if read(lock.GlobalPath()) != before || !gone(filepath.Join(s.home, ".aghub", "owned")) || !gone(filepath.Join(s.home, ".cursor", "skills", "owned")) {
			t.Error("something was written")
		}
	}
}

func TestCarryKeepsTheStoredHash(t *testing.T) {
	for _, known := range []bool{true, false} {
		s := carryEnv(t)
		owner := github(str("main"))
		owner.RefCommit = str("abc123")
		if !known {
			owner.ComputedHash = placeholder
		}
		master := s.held(t, "", "owned", owner)
		want := placeholder
		if known {
			want = *lock.GetSkill("owned").ContentHash
		}
		put(t, filepath.Join(master, "LOCAL-EDIT.md"), "edited\n")
		mustCarry(t, "owned", "", s.a, model.Cursor)
		e := lock.ReadLocal(s.a).Skills["owned"]
		if e.ComputedHash != want || e.Source != "owner/repo" || e.SourceType != "github" || e.Ref == nil || *e.Ref != "main" ||
			e.SkillPath == nil || *e.SkillPath != "owned/SKILL.md" || e.RefCommit == nil || *e.RefCommit != "abc123" {
			t.Errorf("known %v: %+v, want hash %s", known, e, want)
		}
		if gone(filepath.Join(s.a, ".aghub", "owned", "LOCAL-EDIT.md")) {
			t.Error("the edit was not copied")
		}
	}
}

func TestCarryNeverRecordsACredential(t *testing.T) {
	for _, tc := range []struct {
		kind, source, url string
		carried           bool
	}{
		{"git", tokened, tokened, false},
		{"git", "group/repo", "ssh://git:SECRET-TOKEN@gitlab.corp/group/repo.git", false},
		{"git", "group/repo", "ssh://git@gitlab.corp/group/repo.git", true}, // an ssh user is an account
		// Neither type names its host without the URL.
		{"git", "o/r", "https://GITHUB.COM/o/r.git", true},
		{"gitlab", "o/r", "https://gitlab.com/o/r.git", true},
	} {
		s := carryEnv(t)
		s.held(t, "", "tok", &lock.LocalEntry{Source: tc.source, SourceType: tc.kind, SourceURL: &tc.url, Ref: str("main")})
		mustCarry(t, "tok", "", s.a, model.Cursor)
		if gone(filepath.Join(s.a, ".aghub", "tok", "SKILL.md")) || strings.Contains(read(filepath.Join(s.a, "skills-lock.json")), "SECRET") {
			t.Errorf("%s: wrong disk state", tc.url)
		}
		e, ok := lock.ReadLocal(s.a).Skills["tok"]
		if ok != tc.carried || ok && (e.SourceURL == nil || *e.SourceURL != tc.url || e.Source != tc.source || e.SourceType != tc.kind) {
			t.Errorf("%s: %+v", tc.url, e)
		}
	}
}

func TestCarryRefusalNeverEchoesACredential(t *testing.T) {
	secret := &lock.LocalEntry{Source: tokened, SourceType: "git", SourceURL: str(tokened), Ref: str("main")}
	for _, tc := range []struct {
		name         string
		ours, theirs *lock.LocalEntry
		want         string
	}{
		{"in the destination", github(str("main")), secret, "already owned"},
		{"requested, owned", secret, &lock.LocalEntry{Source: "other/x", SourceType: "github"}, "already owned"},
		{"requested, untracked", secret, nil, "different content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := carryEnv(t)
			s.held(t, "", "tok", tc.ours)
			put(t, filepath.Join(s.held(t, s.a, "tok", tc.theirs), "SKILL.md"), "---\nname: tok\ndescription: theirs\n---\n")
			msg := carry(t, "tok", "", s.a, model.Cursor)
			if !strings.Contains(msg, tc.want) || strings.Contains(msg, "SECRET") || !gone(filepath.Join(s.a, ".cursor", "skills", "tok")) {
				t.Error(msg)
			}
		})
	}
}

// install_local_tests.rs: owner, ref and baseline survive an adoption.
func TestCarryOntoAnEqualUntrackedMaster(t *testing.T) {
	s := carryEnv(t)
	owner := github(str("v1"))
	owner.RefCommit, owner.ComputedHash = str("abc123"), strings.Repeat("f", 64)
	seedPythonCache(t, s.held(t, s.a, "carried", owner))
	put(t, filepath.Join(masterOf(t, s.b, "carried"), "scripts", "helper.py"), "x = 1\n")
	symlink(t, s.b, filepath.Join(s.b, "probe"))
	mustCarry(t, "carried", s.a, s.b, model.Claude)
	e := lock.ReadLocal(s.b).Skills["carried"]
	if e.Source != "owner/repo" || e.Ref == nil || *e.Ref != "v1" || e.RefCommit == nil || *e.RefCommit != "abc123" || e.ComputedHash != owner.ComputedHash {
		t.Errorf("%+v", e)
	}
}

// A lock that cannot be read refuses before the copy, not after it.
func TestCarryOntoABrokenLockWritesNothing(t *testing.T) {
	s := carryEnv(t)
	s.held(t, s.a, "owned", github(nil))
	broken := filepath.Join(s.b, "skills-lock.json")
	put(t, broken, "{ not json")
	if msg := carry(t, "owned", s.a, s.b, model.Cursor); msg == "" {
		t.Error("want a refusal")
	}
	if read(broken) != "{ not json" || !gone(filepath.Join(s.b, ".aghub")) || !gone(filepath.Join(s.b, ".cursor", "skills", "owned")) {
		t.Error("something was written")
	}
}

// The lock write is the last step: when it fails the Master and link go again.
func TestCarryRollsBackWhenTheLockWriteFails(t *testing.T) {
	s := carryEnv(t)
	s.held(t, s.a, "owned", github(nil))
	from, to := model.WriteScope{ProjectRoot: s.a}, model.WriteScope{ProjectRoot: s.b}
	lockPath := filepath.Join(s.b, "skills-lock.json")
	m := skillMutation(&Context{Stderr: &bytes.Buffer{}}, s.b)
	// Probe runs while the link is planned, after the lock was found writable.
	m.Probe = func(model.AgentType) {
		if err := os.MkdirAll(filepath.Join(lockPath, "x"), 0o755); err != nil {
			t.Error(err)
		}
	}
	_, err := m.CopyAcross(filepath.Join(s.a, ".aghub", "owned"), model.Cursor, update.CarryLock("owned", from, to))
	if err == nil || gone(lockPath) {
		t.Fatalf("the fixture did not break the lock write: %v", err)
	}
	if !gone(filepath.Join(s.b, ".aghub", "owned")) || !gone(filepath.Join(s.b, ".cursor", "skills", "owned")) {
		t.Errorf("not rolled back after %v", err)
	}
}
