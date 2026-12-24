package skill

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// TestMain keeps the global lock and git's global config inside a temp home.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "skill-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	os.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	lock.Warnf = func(string, ...any) {}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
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
