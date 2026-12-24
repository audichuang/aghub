package skills_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Ports of the tests of crates/core/src/skills/install_fetched.rs.

func wanted(dir string) skills.Fetched {
	source := skill.LockSource{Source: "owner/repo", SourceType: "git", SourceURL: "https://git.example/owner/repo.git"}
	return skills.Fetched{SkillFile: filepath.Join(dir, "SKILL.md"), Source: source, ProjectSource: source,
		SkillPath: "my-skill/SKILL.md"}
}

func TestInstallFetchedLinksAndKeepsTheRawHash(t *testing.T) {
	m, root := project(t)
	source := fetched(t, "my-skill", "body")
	// What the Master copier drops must not refuse the install.
	put(t, filepath.Join(source, "metadata.json"), "{}")
	put(t, filepath.Join(source, "__pycache__", "x.pyc"), "x")

	report, err := m.InstallFetched(wanted(source), []model.AgentType{"claude"})
	if err != nil || !report.WroteLock || !report.CreatedLock {
		t.Fatalf("%+v %v", report, err)
	}
	master := filepath.Join(root, ".aghub", "my-skill")
	if exists(filepath.Join(master, "metadata.json")) || exists(filepath.Join(master, "__pycache__")) {
		t.Error("the Master holds what the copier drops")
	}
	// Through a link, never a copy.
	put(t, filepath.Join(master, "sentinel"), "live")
	if read(t, filepath.Join(root, ".claude", "skills", "my-skill", "sentinel")) != "live" {
		t.Error("the agent does not read the Master")
	}
	hash, err := skill.FolderHash(source)
	e := entryOf(root, "my-skill")
	if err != nil || e.ComputedHash != hash || e.Source != "owner/repo" || e.RefCommit != nil || e.Ref != nil {
		t.Errorf("lock %+v (%v)", e, err)
	}
}

// A lock write that fails takes back the Master and the link it made.
func TestInstallFetchedRollsBack(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return // no mode bits to fail the write with
	}
	m, root := project(t)
	for _, dir := range []string{".aghub", ".agents", filepath.Join(".claude", "skills")} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	held, err := lock.Acquire("test", lock.Project(root)) // creates the lock file
	if err != nil {
		t.Fatal(err)
	}
	held.Release()
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o755)

	if _, err := m.InstallFetched(wanted(fetched(t, "my-skill", "body")), []model.AgentType{"claude"}); err == nil {
		t.Fatal("the lock cannot be written")
	}
	for _, left := range []string{".aghub/my-skill", ".claude/skills/my-skill", "skills-lock.json"} {
		if exists(filepath.Join(root, filepath.FromSlash(left))) {
			t.Error("left behind:", left)
		}
	}
}
