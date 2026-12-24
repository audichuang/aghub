package update

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

func TestSkillFileStaysInTheTree(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "skills", "a", "SKILL.md"), "x")
	writeFile(t, filepath.Join(outside, "SKILL.md"), "x")
	real, err := paths.Canonicalize(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := skillFile(root, "skills/a/SKILL.md"); !ok || got != paths.Join(paths.Join(real, "skills/a"), "SKILL.md") {
		t.Error(got, ok)
	}
	for _, path := range []string{"/etc/passwd", "../../secret/SKILL.md"} {
		if got, ok := skillFile(root, path); ok {
			t.Error(path, "gave", got)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	// A linked folder, and a linked marker, that leave the tree.
	writeFile(t, filepath.Join(root, "skills", "b", "keep"), "x")
	if err := os.Symlink(filepath.Join(outside, "SKILL.md"), filepath.Join(root, "skills", "b", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"escape/SKILL.md", "skills/b/SKILL.md"} {
		if got, ok := skillFile(root, path); ok {
			t.Error(path, "gave", got)
		}
	}
	// A marker linked within its folder keeps the lock's folder as parent.
	writeFile(t, filepath.Join(root, "skills", "c", "docs", "SKILL.md"), "x")
	if err := os.Symlink(filepath.Join("docs", "SKILL.md"), filepath.Join(root, "skills", "c", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if got, ok := skillFile(root, "skills/c/SKILL.md"); !ok || got != paths.Join(paths.Join(real, "skills/c"), "SKILL.md") {
		t.Error(got, ok)
	}
}
