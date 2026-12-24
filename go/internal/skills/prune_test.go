package skills

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

const entry = `{"source":"o/r","sourceType":"github","sourceUrl":"u","skillFolderHash":"","computedHash":"h",` +
	`"installedAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"}`

func lockOf(version string, names ...string) string {
	body := ""
	for i, name := range names {
		if i > 0 {
			body += ","
		}
		body += `"` + name + `":` + entry
	}
	return `{"version":` + version + `,"skills":{` + body + `}}`
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// globalWorld is a home holding one skill and a lock naming it and an orphan.
func globalWorld(t *testing.T) (home, lockPath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Windows home ignores the environment")
	}
	home = isolate(t)
	writeSkill(t, filepath.Join(home, ".claude", "skills", "kept"), "kept")
	lockPath = filepath.Join(home, "state", "skills", ".skill-lock.json")
	write(t, lockPath, lockOf("3", "gone", "kept"))
	return home, lockPath
}

func pruned(t *testing.T, scope model.WriteScope, prune func(model.WriteScope) ([]string, error), want ...string) {
	t.Helper()
	got, err := prune(scope)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("pruned %v, want %v (%v)", got, want, err)
	}
}

func TestPrune(t *testing.T) {
	_, lockPath := globalWorld(t)
	root := tempDir(t)
	project := filepath.Join(root, "skills-lock.json")
	write(t, project, lockOf("1", "also-gone"))
	before, projectBefore := content(t, lockPath), content(t, project)

	pruned(t, model.WriteScope{}, PreviewPrune, "gone")
	if content(t, lockPath) != before {
		t.Fatal("a preview must not write")
	}
	pruned(t, model.WriteScope{}, Prune, "gone")
	pruned(t, model.WriteScope{}, Prune)
	if content(t, project) != projectBefore {
		t.Error("the global prune must not touch the project lock")
	}
	pruned(t, model.WriteScope{ProjectRoot: root}, Prune, "also-gone")
}

// An entry stays while its folder is on disk, whatever its name; a folder
// without a manifest and a skill bundled inside another do not count.
func TestPruneDiskSet(t *testing.T) {
	home, lockPath := globalWorld(t)
	skills := filepath.Join(home, ".claude", "skills")
	writeSkill(t, filepath.Join(skills, "中文"), "中文")
	writeSkill(t, filepath.Join(skills, "kept", "nested"), "nested")
	write(t, filepath.Join(skills, "empty", "notes"), "x")
	write(t, lockPath, lockOf("3", "empty", "kept", "nested", "中文"))
	pruned(t, model.WriteScope{}, Prune, "empty", "nested")
}

func TestPruneAbortsOnAnUnreadableDir(t *testing.T) {
	unixOnly(t)
	home, lockPath := globalWorld(t)
	before := content(t, lockPath)
	dir := filepath.Join(home, ".cursor", "skills")
	writeSkill(t, filepath.Join(dir, "x"), "x")
	lockDir(t, dir, 0)
	if got, err := Prune(model.WriteScope{}); err == nil || content(t, lockPath) != before {
		t.Fatalf("the lock must stay: pruned %v, %v", got, err)
	}
}

func TestPruneScope(t *testing.T) {
	globalWorld(t)
	if got := PruneScope(model.ProjectOnly, ""); got.Pruned != nil || got.Would != nil || got.Error != "" {
		t.Errorf("a project prune without a root does not run: %+v", got)
	}
	if got := PruneScope(model.Both, ""); !slices.Equal(got.Pruned, []string{"gone"}) {
		t.Errorf("both without a root prunes the global lock: %+v", got)
	}
}
