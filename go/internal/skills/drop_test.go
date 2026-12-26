package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// Deleting stops after the links went, at something no look ahead could see.
func TestRemovalThatFailsLateLeavesTheSkillInPlace(t *testing.T) {
	r, root := project(t)
	held(t, root, "late", "claude")
	master, link := filepath.Join(root, ".aghub", "late"), slot(root, "claude", "late")
	write(t, filepath.Join(master, "zz", "f"), "x")
	beforeDrop = func(stage string) { testhome.Restrict(t, filepath.Join(stage, "late", "zz"), 0o555) }
	t.Cleanup(func() { beforeDrop = func(string) {}; testhome.Unrestrict(root) })
	for range 2 {
		if got := kinds(remove(t, r, "late", of(model.Claude))); got[0] != verdictPartial {
			t.Fatal(got)
		}
		if _, err := os.Stat(filepath.Join(link, "SKILL.md")); err != nil || !there(filepath.Join(master, "zz", "f")) {
			t.Fatal("it is not in place:", err)
		}
	}
	beforeDrop = func(string) {}
	testhome.Unrestrict(root)
	if got := kinds(remove(t, r, "late", of(model.Claude))); got[0] != verdictRemoved || there(master) || there(link) {
		t.Fatal(got, there(master), there(link))
	}
}
