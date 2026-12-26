package skills

// Unit tests ported from crates/core/src/skills/{update,resync,rename,install_fetched}.rs
// and crates/cli/src/commands/apply_update.rs that need unexported parts.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func contentOf(path string) string {
	content, _ := os.ReadFile(path)
	return string(content)
}

func present(path string) bool { _, err := os.Lstat(path); return err == nil }

// scoped is an isolated project scope.
func scoped(t *testing.T) (Mutation, string) {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{"HOME": home, "USERPROFILE": home,
		"XDG_STATE_HOME": filepath.Join(home, "state"), "AGHUB_DATA_DIR": filepath.Join(home, "data")} {
		t.Setenv(name, value)
	}
	root := t.TempDir()
	return Mutation{Scope: model.WriteScope{ProjectRoot: root}}, root
}

func TestSwapReplacesTheTargetAndSkipsLinks(t *testing.T) {
	m, root := scoped(t)
	source, target := filepath.Join(root, "source"), filepath.Join(root, "missing-parent", "target")
	writeFile(t, filepath.Join(source, "SKILL.md"), "new")
	writeFile(t, filepath.Join(source, "nested", "file.txt"), "nested")
	linked := os.Symlink(filepath.Join(root, "outside"), filepath.Join(source, "link")) == nil
	for _, old := range []bool{false, true} {
		if old {
			writeFile(t, filepath.Join(target, "old.txt"), "old")
		}
		swaps, err := m.prepareSwaps(source, []string{target})
		if err != nil {
			t.Fatal(err)
		}
		if err := swaps[0].commit(); err != nil {
			t.Fatal(err)
		}
		m.cleanup(swaps[0].backupRoot)
		m.cleanup(swaps[0].stageRoot)
		if contentOf(filepath.Join(target, "SKILL.md")) != "new" || !present(filepath.Join(target, "nested", "file.txt")) ||
			present(filepath.Join(target, "old.txt")) || linked && present(filepath.Join(target, "link")) {
			t.Fatal("the target does not hold the source")
		}
	}
}

// installed lays out two targets holding "old" and a source holding "new".
func installedPair(t *testing.T, root string) (source, first, second string) {
	source, first, second = filepath.Join(root, "source"), filepath.Join(root, "first", "skill"), filepath.Join(root, "second", "skill")
	writeFile(t, filepath.Join(source, "SKILL.md"), "new")
	writeFile(t, filepath.Join(first, "SKILL.md"), "old")
	writeFile(t, filepath.Join(second, "SKILL.md"), "old")
	return source, first, second
}

func TestSwapCommitFailureRollsBackAnEarlierSwap(t *testing.T) {
	m, root := scoped(t)
	source, first, second := installedPair(t, root)
	swaps, err := m.prepareSwaps(source, []string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	// The second target cannot move into an occupied backup.
	writeFile(t, filepath.Join(swaps[1].backup, "occupied"), "x")
	if err := swaps[0].commit(); err != nil {
		t.Fatal(err)
	}
	if swaps[1].commit() == nil || contentOf(filepath.Join(first, "SKILL.md")) != "new" {
		t.Fatal("the fixture must fail after an earlier swap")
	}
	if failed := m.rollbackSwaps(swaps); failed != "" {
		t.Fatal(failed)
	}
	if contentOf(filepath.Join(first, "SKILL.md")) != "old" || contentOf(filepath.Join(second, "SKILL.md")) != "old" {
		t.Error("not restored")
	}
}

func TestSwapRollbackFailureKeepsAndNamesTheBackup(t *testing.T) {
	m, root := scoped(t)
	source, first, _ := installedPair(t, root)
	swaps, err := m.prepareSwaps(source, []string{first})
	if err != nil {
		t.Fatal(err)
	}
	if err := swaps[0].commit(); err != nil {
		t.Fatal(err)
	}
	backup := swaps[0].backup
	// Every filesystem refuses a NUL, so the rollback itself fails.
	swaps[0].target = "invalid\x00target"
	failed := m.rollbackSwaps(swaps)
	if !strings.Contains(failed, "original retained at "+backup) || contentOf(filepath.Join(backup, "SKILL.md")) != "old" {
		t.Fatalf("%q, backup %q", failed, contentOf(filepath.Join(backup, "SKILL.md")))
	}
}

func TestUpdateLockHash(t *testing.T) {
	m, root := scoped(t)
	err := lock.ModifyGlobal(func(f *lock.GlobalFile) {
		f.Skills["legacy"] = lock.GlobalEntry{Source: "owner/repo", SourceType: "github", SkillFolderHash: "tree-v1"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.ModifyLocal(root, func(f *lock.LocalFile) {
		f.Skills["legacy"] = lock.LocalEntry{Source: "owner/repo", SourceType: "github", ComputedHash: "old"}
	}); err != nil {
		t.Fatal(err)
	}
	commit := "deadbeefcafef00d"
	if err := updateLockHash("legacy", model.WriteScope{}, "content-v2", "", &commit); err != nil {
		t.Fatal(err)
	}
	g := lock.ReadGlobal().Skills["legacy"]
	// The npx folder hash no longer describes the content.
	if g.ContentHash == nil || *g.ContentHash != "content-v2" || g.SkillFolderHash != "" || g.RefCommit == nil || *g.RefCommit != commit {
		t.Errorf("global %+v", g)
	}
	if err := updateLockHash("legacy", m.Scope, "content-v2", "", &commit); err != nil {
		t.Fatal(err)
	}
	if e := lock.ReadLocal(root).Skills["legacy"]; e.ComputedHash != "content-v2" || e.RefCommit == nil || *e.RefCommit != commit {
		t.Errorf("project %+v", e)
	}
	if err := updateLockHash("absent", m.Scope, "h", "", nil); err == nil || err.Error() != "skill is not in project lock" {
		t.Error(err)
	}
}

// Every refusal carries the code both surfaces publish.
func TestResyncCodes(t *testing.T) {
	code := func(err error) (string, bool) {
		var e *ResyncError
		if !errors.As(err, &e) {
			return "", false
		}
		return e.Code, e.Retryable()
	}
	for _, c := range []struct {
		err       error
		code      string
		retryable bool
	}{
		{lockBusy(&lock.Error{Kind: lock.KindWouldBlock, Msg: "busy"}), "SKILL_MUTATION_LOCK_BUSY", true},
		{lockBusy(os.ErrPermission), "IO_ERROR", false},
		{hashFailed("x"), "SKILL_SYNC_ERROR", false},
		{swapFailed("x"), "SKILL_SYNC_ERROR", false},
		{parseFailed("x"), "SKILL_PARSE_FAILED", false},
	} {
		if got, retryable := code(c.err); got != c.code || retryable != c.retryable {
			t.Errorf("%v: %q %v", c.err, got, retryable)
		}
	}
}

func TestRenameRefusals(t *testing.T) {
	var refused *RenameError
	if err := DistinctNames("old skill", "old-skill"); !errors.As(err, &refused) || refused.Code != CodeRenameTargetExists {
		t.Error("names sharing a directory passed:", err)
	}
	if err := DistinctNames("old-skill", "new-skill"); err != nil {
		t.Error(err)
	}
	if err := TargetExists("newname"); !errors.As(err, &refused) || refused.Code != CodeRenameTargetExists ||
		!strings.Contains(refused.Message, "newname") {
		t.Error(err)
	}
	if msg := RenamedMessage("old", "new"); !strings.Contains(msg, "'old'") || !strings.Contains(msg, "'new'") {
		t.Error(msg)
	}
}

// After the old skill is gone, a rollback restores it, its Referrer as a link,
// and takes out only what the install created.
func TestRenameRestoresTheReferrerAndKeepsWhatItFound(t *testing.T) {
	m, root := scoped(t)
	store, claude := filepath.Join(root, ".aghub"), filepath.Join(root, ".claude", "skills")
	old := filepath.Join(store, "old-skill")
	original := "---\nname: old-skill\ndescription: d\n---\n"
	writeFile(t, filepath.Join(old, "SKILL.md"), original)
	link := filepath.Join(claude, "old-skill")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	saved, err := m.snapshot("old-skill", []string{claude})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(saved.dir)

	fresh := filepath.Join(store, "new-skill")
	writeFile(t, filepath.Join(fresh, "SKILL.md"), "new")
	other := filepath.Join(root, ".other", "skills")
	for _, dir := range []string{claude, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(fresh, filepath.Join(dir, "new-skill")); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.removePaths("", "old-skill", []string{link, old}, allowedRoots([]string{claude}, root), &saved); err != nil || present(link) || present(old) {
		t.Fatal("not removed: ", err)
	}

	// A Master and a Referrer the install only found stay.
	Rollback("new-skill", m.Scope, []string{claude}, false)
	if present(filepath.Join(claude, "new-skill")) || !present(filepath.Join(other, "new-skill")) ||
		contentOf(filepath.Join(fresh, "SKILL.md")) != "new" {
		t.Error("the rollback took the wrong paths")
	}
	Rollback("new-skill", m.Scope, []string{other}, true)
	m.restore(saved)
	if present(fresh) || contentOf(filepath.Join(old, "SKILL.md")) != original {
		t.Error("the old Master was not restored")
	}
	if got, err := os.Readlink(link); err != nil || got != old {
		t.Error("the Referrer is not a link again:", got, err)
	}
}

// Rust injects the stray file with a test hook; the check itself is what
// refuses, and the caller's rollback is pinned by TestInstallFetchedRollsBack.
func TestVerifyMasterRefusesOtherContent(t *testing.T) {
	m, root := scoped(t)
	source := filepath.Join(root, "src")
	master := filepath.Join(root, ".aghub", "my-skill")
	for _, dir := range []string{source, master} {
		writeFile(t, filepath.Join(dir, "SKILL.md"), "body")
	}
	if err := verifyMaster("my-skill", m.Scope, source); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(master, "stray.txt"), "x")
	if err := verifyMaster("my-skill", m.Scope, source); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatal(err)
	}
}
