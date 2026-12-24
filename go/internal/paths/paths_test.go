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

func TestResolveExistingFollowsSymlinkBeforeDotDot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "real", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "inner"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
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
