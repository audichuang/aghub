package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestJoinKeepsPathsAsWritten(t *testing.T) {
	sep := string(os.PathSeparator)
	for _, c := range [][3]string{
		{"a", "b/c", "a" + sep + "b/c"},
		{"a" + sep, "b", "a" + sep + "b"},
		{"a//./x", "..", "a//./x" + sep + ".."},
		{"", "agents/skills", "agents/skills"},
		{"a", "", "a" + sep},
	} {
		if got := Join(c[0], c[1]); got != c[2] {
			t.Errorf("Join(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// The Windows-only branch of Join, checked on every OS: what std's PathBuf::push
// does to a \\?\ path.
func TestJoinVerbatim(t *testing.T) {
	for _, c := range [][3]string{
		{`\\?\C:\a`, "skills/b/SKILL.md", `\\?\C:\a\skills\b\SKILL.md`},
		{`\\?\C:\a\`, `b\c`, `\\?\C:\a\b\c`},
		{`\\?\C:\a\b`, "./c//../d/", `\\?\C:\a\b\d`},
		{`\\?\C:\a`, "../../..", `\\?\C:\`},
		{`\\?\C:\`, "a", `\\?\C:\a`},
		{`\\?\C:\a\b`, "/x", `\\?\C:\x`},
		{`\\?\UNC\host\share\a`, "../../b", `\\?\UNC\host\share\b`},
	} {
		if got := joinVerbatim(c[0], c[1]); got != c[2] {
			t.Errorf("joinVerbatim(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// The middle entry cannot go: what precedes it in the directory's order is
// deleted and what follows stays.
func TestRemoveDirAllStopsAtTheFirstLeftover(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "f"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(dir, entries[2].Name())
	if runtime.GOOS == "windows" { // an open file has no delete sharing
		f, err := os.Open(filepath.Join(stuck, "f"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
	} else {
		if err := os.Chmod(stuck, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(stuck, 0o755)
	}
	if err := RemoveDirAll(dir); err == nil {
		t.Fatal("the leftover was not reported")
	}
	for i, e := range entries {
		if got, want := Exists(filepath.Join(dir, e.Name())), i >= 2; got != want {
			t.Errorf("entry %d (%s) exists = %t, want %t", i, e.Name(), got, want)
		}
	}
}

func TestResolveExistingFollowsSymlinkBeforeDotDot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "real", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "inner"), filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	base, err := Canonicalize(root) // \\?\ form on Windows
	if err != nil {
		t.Fatal(err)
	}
	sep := string(os.PathSeparator)
	// std::path::absolute collapses ".." before the filesystem sees it on Windows.
	dotdot := filepath.Join(base, "real", "missing", "leaf")
	if runtime.GOOS == "windows" {
		dotdot = filepath.Join(base, "missing", "leaf")
	}
	for in, want := range map[string]string{
		root + sep + "link" + sep + ".." + sep + "missing" + sep + "leaf": dotdot,
		root + sep + "link" + sep + "missing":                             filepath.Join(base, "real", "inner", "missing"),
	} {
		if got := ResolveExisting(in); got != want {
			t.Errorf("ResolveExisting(%q) = %q, want %q", in, got, want)
		}
	}
}
