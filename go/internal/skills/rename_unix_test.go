//go:build !windows

package skills_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/skills"
)

// Ports of the tests of crates/core/src/skills/rename.rs.

func accept(t *testing.T, m skills.Mutation, root string) error {
	t.Helper()
	wantedNew := wanted(fetched(t, "new-skill", "new"))
	wantedNew.SkillPath = "new-skill/SKILL.md"
	_, _, err := m.AcceptRename(skills.Rename{Old: "old-skill", New: "new-skill", Fetched: wantedNew,
		Unchanged: func() error { return nil }, Scan: holders(root)})
	return err
}

// A Referrer only a disabled agent reads keeps the old Master alive.
func TestRenameKeepsADisabledAgentsMaster(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AGHUB_DATA_DIR", data)
	put(t, filepath.Join(data, "agents.json"), `{"disabled":["kiro"]}`)
	m, root := project(t)
	master := filepath.Join(root, ".aghub", "old-skill")
	put(t, filepath.Join(master, "SKILL.md"), skillDoc("old-skill", "original"))
	claude := filepath.Join(root, ".claude", "skills", "old-skill")
	kiro := filepath.Join(root, ".kiro", "skills", "old-skill")
	symlink(t, master, claude)
	symlink(t, master, kiro)
	tracked(t, root, "old-skill")

	if err := accept(t, m, root); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(kiro, "SKILL.md")) != skillDoc("old-skill", "original") {
		t.Error("the disabled agent lost its skill")
	}
	if exists(claude) || !exists(filepath.Join(root, ".claude", "skills", "new-skill", "SKILL.md")) {
		t.Error("the managed agent still has the old link, or lacks the new one")
	}
	if entryOf(root, "old-skill").Source != "" || entryOf(root, "new-skill").Source != "owner/repo" {
		t.Error("lock:", entryOf(root, "new-skill"))
	}
}

// A removal that fails half way, after the new skill is in place, undoes the
// install and puts the old skill back.
func TestRenameRollsBackAFailedRemoval(t *testing.T) {
	if os.Geteuid() == 0 {
		return // root ignores the read-only bit
	}
	m, root := project(t)
	copies := []string{
		filepath.Join(root, ".claude", "skills", "old-skill"),
		filepath.Join(root, ".cursor", "skills", "old-skill"),
		// Found by its declared name, not by the folder's: removed, so it has
		// to be in the snapshot too.
		filepath.Join(root, ".claude", "skills", "team", "legacy"),
	}
	for _, dir := range copies {
		put(t, filepath.Join(dir, "SKILL.md"), skillDoc("old-skill", "original"))
	}
	tracked(t, root, "old-skill")
	if err := os.Chmod(copies[1], 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(copies[1], 0o755)

	if err := accept(t, m, root); err == nil {
		t.Fatal("the old copy cannot be removed")
	}
	os.Chmod(copies[1], 0o755)
	for _, dir := range copies {
		if read(t, filepath.Join(dir, "SKILL.md")) != skillDoc("old-skill", "original") {
			t.Error("not restored:", dir)
		}
	}
	for _, left := range []string{".aghub/new-skill", ".claude/skills/new-skill", ".cursor/skills/new-skill"} {
		if exists(filepath.Join(root, filepath.FromSlash(left))) {
			t.Error("left behind:", left)
		}
	}
	if entryOf(root, "old-skill").ComputedHash != "old" || entryOf(root, "new-skill").Source != "" {
		t.Error("lock changed")
	}
}
