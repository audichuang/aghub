package update

// Ports of the tests of crates/skill-update/src/mutation.rs, over a local git
// repository standing in for the remote.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

const fixtureURL = "https://fixture.invalid/o/r.git"

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func manifestOf(name, body string) string {
	return "---\nname: " + name + "\ndescription: " + body + "\n---\n\n" + body + "\n"
}

// remote serves fixtureURL from a repository holding the manifests, keyed by
// folder, and returns its tip.
func remote(t *testing.T, manifests map[string]string) string {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "o", "r.git")
	for folder, content := range manifests {
		writeFile(t, filepath.Join(repo, folder, "SKILL.md"), content)
	}
	url := filepath.ToSlash(root)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	config := filepath.Join(root, "gitconfig")
	writeFile(t, config, "[url \"file://"+url+"/\"]\n\tinsteadOf = https://fixture.invalid/\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	var out []byte
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "x"},
		{"rev-parse", "HEAD"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		var err error
		if out, err = cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return strings.TrimSpace(string(out))
}

func gitDeps(t *testing.T, asked *[]string) Deps {
	cache := t.TempDir()
	return Deps{
		Token: func(source string) string {
			if asked != nil {
				*asked = append(*asked, source)
			}
			return ""
		},
		NewRepository: func() *Repository { return NewRepository(cache, output.Log{}) },
	}
}

// lockRemote records name as installed from fixtureURL at main.
func lockRemote(t *testing.T, scope model.WriteScope, name, skillPath string) {
	t.Helper()
	ref, url := "main", fixtureURL
	err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		f.Skills[name] = lock.LocalEntry{Source: "o/r", SourceType: "git", SourceURL: &url, Ref: &ref,
			SkillPath: &skillPath, ComputedHash: "old"}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func scanner(scope model.WriteScope, scans *int) func() []skills.Holder {
	return func() []skills.Holder {
		if scans != nil {
			*scans++
		}
		var out []skills.Holder
		for _, a := range load.Managed(model.ProjectOnly, scope.ProjectRoot, output.Log{}) {
			out = append(out, skills.Holder{Agent: a.Agent, Skills: a.Skills})
		}
		return out
	}
}

func mutation(scope model.WriteScope) skills.Mutation {
	return skills.Mutation{Scope: scope, Probe: func(model.AgentType) {}}
}

// A batch reads the lock and the agents once to plan and fetches its source
// once; each row then reads again inside its own transaction.
func TestApplyLockedBatch(t *testing.T) {
	scope := isolated(t)
	manifests := map[string]string{}
	names := []string{"one", "two", "stored"}
	for _, name := range names {
		manifests["skills/"+name] = manifestOf(name, "new")
		lockRemote(t, scope, name, "skills/"+name+"/SKILL.md")
	}
	tip := remote(t, manifests)
	installed := map[string]string{
		"one": ".claude/skills/one", "two": ".claude/skills/two",
		"stored": ".aghub/stored", // no agent reads it
	}
	for name, dir := range installed {
		writeFile(t, filepath.Join(scope.ProjectRoot, dir, "SKILL.md"), manifestOf(name, "old"))
	}
	var asked []string
	scans := 0
	rows := gitDeps(t, &asked).ApplyLocked(mutation(scope), append(names, "one"), nil, scanner(scope, &scans))
	if len(rows) != 3 || scans != 1+len(names) || !slices.Equal(asked, []string{fixtureURL}) {
		t.Fatalf("%d rows, %d scans, asked %v", len(rows), scans, asked)
	}
	entries := lock.ReadLocal(scope.ProjectRoot).Skills
	for _, row := range rows {
		content, _ := os.ReadFile(filepath.Join(scope.ProjectRoot, installed[row.Name], "SKILL.md"))
		if row.Err != nil || string(content) != manifestOf(row.Name, "new") {
			t.Errorf("%s: %v %q", row.Name, row.Err, content)
		}
		if e := entries[row.Name]; e.RefCommit == nil || *e.RefCommit != tip {
			t.Errorf("%s records %v, not %s", row.Name, e.RefCommit, tip)
		}
	}
}

// What was fetched before Ctrl-C, while another source still loads, is not written.
func TestNoWriteBeginsAfterStop(t *testing.T) {
	scope := isolated(t)
	remote(t, map[string]string{"skills/one": manifestOf("one", "new"), "skills/two": manifestOf("two", "new")})
	copied := filepath.Join(scope.ProjectRoot, ".claude", "skills", "one", "SKILL.md")
	for _, name := range []string{"one", "two"} {
		lockRemote(t, scope, name, "skills/"+name+"/SKILL.md")
		writeFile(t, filepath.Join(scope.ProjectRoot, ".claude", "skills", name, "SKILL.md"), manifestOf(name, "old"))
	}
	if err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		e, elsewhere := f.Skills["two"], fixtureURL+"-slow"
		e.SourceURL = &elsewhere
		f.Skills["two"] = e
	}); err != nil {
		t.Fatal(err)
	}
	deps, m := gitDeps(t, nil), mutation(scope)
	m.OverwriteEdits = true
	resume := func() {}
	defer func() { resume() }()
	deps.Token = func(source string) string {
		if source != fixtureURL {
			resume = git.Stop()
		}
		return ""
	}
	rows := deps.ApplyLocked(m, []string{"one", "two"}, nil, scanner(scope, nil))
	content, _ := os.ReadFile(copied)
	if rows[0].Err == nil || rows[0].Err.Error() != git.ErrStopped.Error() || rows[1].Err == nil || string(content) != manifestOf("one", "old") {
		t.Errorf("%v, %v\n%s", rows[0].Err, rows[1].Err, content)
	}
}

// A lock path names the folder or its SKILL.md.
func TestResyncFetchedBySkillPathSpelling(t *testing.T) {
	for _, path := range []string{"skills/sync-me/SKILL.md", "skills/sync-me"} {
		scope := isolated(t)
		tip := remote(t, map[string]string{"skills/sync-me": manifestOf("sync-me", "new")})
		lockRemote(t, scope, "sync-me", "skills/sync-me/SKILL.md")
		writeFile(t, filepath.Join(scope.ProjectRoot, ".claude", "skills", "sync-me", "SKILL.md"), manifestOf("sync-me", "old"))
		before, ok := captureCoordinates("sync-me", scope)
		tree, err := gitDeps(t, nil).open(SourceRef{fixtureURL, "main", true}, []Folder{{Path: "skills/sync-me"}}, false)
		if err != nil || !ok {
			t.Fatal(err)
		}
		defer tree.Remove()
		swapped, _, err := gitDeps(t, nil).ResyncFetched(mutation(scope), tree, "sync-me", fixtureURL, path, &before, scanner(scope, nil))
		if err != nil || len(swapped) != 1 {
			t.Fatal(path, swapped, err)
		}
		if e := lock.ReadLocal(scope.ProjectRoot).Skills["sync-me"]; e.RefCommit == nil || *e.RefCommit != tip {
			t.Error(path, e.RefCommit)
		}
	}
}

func TestRenameFindsAMovedSkill(t *testing.T) {
	scope := isolated(t)
	remote(t, map[string]string{"one/two/three/four/five/six/renamed": manifestOf("renamed-skill", "moved")})
	lockRemote(t, scope, "old-skill", "old/location/SKILL.md")
	writeFile(t, filepath.Join(scope.ProjectRoot, ".claude", "skills", "old-skill", "SKILL.md"), manifestOf("old-skill", "old"))
	if _, _, err := gitDeps(t, nil).Rename(mutation(scope), "old-skill", "renamed-skill", nil, scanner(scope, nil)); err != nil {
		t.Fatal(err)
	}
	e := lock.ReadLocal(scope.ProjectRoot).Skills["renamed-skill"]
	if e.SkillPath == nil || *e.SkillPath != "one/two/three/four/five/six/renamed/SKILL.md" {
		t.Error(e.SkillPath)
	}
}

// resolves counts the resolutions a fetch spends.
type resolves struct {
	git.RepoFetchBackend
	count *int
}

func (r resolves) Resolve(git.SourceRef, *git.Credentials) (git.RepoSnapshot, error) {
	*r.count++
	return git.RepoSnapshot{CommitOID: strings.Repeat("1", 40)}, nil
}

func (resolves) ReadTree(git.RepoSnapshot) (git.RepoTree, error) { return git.RepoTree{}, nil }

func (resolves) ReadBlobs(git.RepoSnapshot, []string) ([]git.Blob, error) { return nil, nil }

func (resolves) Materialize(git.RepoSnapshot, []string, string) error { return nil }

func TestPinnedFetchDoesNotResolveAgain(t *testing.T) {
	rest, fallback := 0, 0
	repo := &Repository{REST: resolves{count: &rest}, Git: resolves{count: &fallback}}
	pinned, err := repo.Resolve(SourceRef{Source: "https://github.com/owner/repo"}, "")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.FetchSkills(pinned, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree.Remove()
	if rest != 1 || fallback != 0 {
		t.Error(rest, fallback)
	}
}
