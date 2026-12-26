package skills

// The rest of the unit tests of prune.rs. The injected scanners of the Rust
// ones have no seam here; the real directories stand in for them.

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// prune.rs combine_prune_* and prune_status_failure_*: the `--all` fold lives in
// the CLI here, so only the single-scope reconcile is a core matter.
func TestPruneScopeFailureReportsNothingPruned(t *testing.T) {
	_, root := project(t)
	write(t, filepath.Join(root, "skills-lock.json"), "<<<<<<< HEAD\n")
	got := PruneScope(model.ProjectOnly, root)
	if got.Error == "" || got.Pruned == nil || len(got.Pruned) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestPruneEntries(t *testing.T) {
	_, lockPath := globalWorld(t)
	// An orphan whose folder is still on disk stays, under npx's spelling of it.
	writeSkill(t, filepath.Join(os.Getenv("HOME"), ".claude", "skills", "i-stanbul"), "x")
	write(t, lockPath, lockOf("3", "kept", "İstanbul"))
	pruned(t, model.WriteScope{}, Prune)
	if !strings.Contains(content(t, lockPath), "İstanbul") {
		t.Error("the entry went")
	}
}

func TestProjectPruneLeavesTheGlobalLock(t *testing.T) {
	_, lockPath := globalWorld(t)
	before := content(t, lockPath)
	root := tempDir(t)
	project := filepath.Join(root, "skills-lock.json")
	write(t, project, lockOf("1", "proj-gone"))
	pruned(t, model.WriteScope{ProjectRoot: root}, Prune, "proj-gone")
	if content(t, lockPath) != before || strings.Contains(content(t, project), "proj-gone") {
		t.Error("a project prune writes the project lock only")
	}
}

func TestDiskNames(t *testing.T) {
	root := tempDir(t)
	dir := filepath.Join(root, "skills")
	writeSkill(t, filepath.Join(dir, "alpha"), "alpha")
	writeSkill(t, filepath.Join(dir, "alpha", "bundled"), "bundled")
	write(t, filepath.Join(dir, "not-a-skill", "README.md"), "x")
	got, err := diskNames([]string{dir, filepath.Join(root, "nope")}, nil)
	if err != nil || len(got) != 1 || !got["alpha"] {
		t.Errorf("%v %v", got, err)
	}
}

// A directory that cannot be proven empty stops the prune.
func TestPruneAbortsOnAnInaccessibleDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a path through a file is only \"not found\" on Windows")
	}
	home, lockPath := globalWorld(t)
	before := content(t, lockPath)
	write(t, filepath.Join(home, ".cursor"), "not a directory")
	if _, err := diskNames([]string{filepath.Join(home, ".cursor", "skills")}, nil); err == nil {
		t.Fatal("ENOTDIR is not absence")
	}
	if got, err := Prune(model.WriteScope{}); err == nil || content(t, lockPath) != before {
		t.Fatalf("the lock must stay: pruned %v, %v", got, err)
	}
}

func TestPreviewPruneForRemoval(t *testing.T) {
	_, lockPath := globalWorld(t)
	before := content(t, lockPath)
	r := removerFor("")
	got := r.previewPrune([]string{filepath.Join(os.Getenv("HOME"), ".claude", "skills", "kept")})
	if !slices.Equal(got.Would, []string{"gone", "kept"}) || content(t, lockPath) != before {
		t.Errorf("the doomed folder counts as gone: %+v", got)
	}
}
