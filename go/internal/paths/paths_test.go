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
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root+"/real/inner", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"/real/inner", root+"/link"); err != nil {
		t.Fatal(err)
	}
	if got, want := ResolveExisting(root+"/link/../missing/leaf"), root+"/real/missing/leaf"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
