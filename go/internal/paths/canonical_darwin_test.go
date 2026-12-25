package paths

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Rust resolves with realpath(3); /bin/realpath prints its answer.
func TestCanonicalizeIsRealpath(t *testing.T) {
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, "Proj", "Ünïcode", "Inner"), 0o755))
	must(t, os.Symlink(filepath.Join(root, "proj", "ünïcode"), filepath.Join(root, "Link")))
	must(t, os.Mkdir(filepath.Join(root, "Proj", "Closed"), 0o100))
	t.Chdir(filepath.Join(root, "Proj"))
	mounts, err := filepath.Glob("/System/Volumes/*")
	must(t, err)
	for _, path := range append(mounts,
		root, root+"/proj", root+"/PROJ/ÜNÏCODE/inner", root+"/link/INNER/..", root+"/link/..", root+"/proj/closed",
		".", "..", "ünïcode", "/", "/dev", "/users", "/TMP", "/var", "/system/volumes/data/users",
	) {
		out, err := exec.Command("/bin/realpath", path).Output()
		must(t, err)
		want := strings.TrimSuffix(string(out), "\n")
		if got, err := Canonicalize(path); err != nil || got != want {
			t.Errorf("%q: got %q (%v), want %q", path, got, err, want)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
