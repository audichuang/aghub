package skill

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// TestMain keeps the global lock and git's global config inside a temp home.
func TestMain(m *testing.M) {
	lock.Warnf = func(string, ...any) {}
	testhome.Main(m, func(home string) {
		os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
		os.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	})
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// tree writes files ("/"-separated, relative to a new temp dir) and returns it.
func tree(t testing.TB, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		put(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return root
}

func put(t testing.TB, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o644))
}

func md(name string) string {
	return "---\nname: " + name + "\ndescription: Test skill\n---\n# Instructions"
}
