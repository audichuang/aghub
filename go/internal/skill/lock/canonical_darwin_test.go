package lock

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rust resolves with realpath(3); /bin/realpath prints its answer.
func TestCanonicalizeIsRealpath(t *testing.T) {
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, "Proj", "Ünïcode", "Inner"), 0o755))
	must(t, os.Symlink(filepath.Join(root, "proj", "ünïcode"), filepath.Join(root, "Link")))
	must(t, os.Mkdir(filepath.Join(root, "Proj", "Closed"), 0o100))
	mounts, err := filepath.Glob("/System/Volumes/*")
	must(t, err)
	for _, path := range append(mounts,
		root, root+"/proj", root+"/PROJ/ÜNÏCODE/inner", root+"/link/INNER/..", root+"/link/..", root+"/proj/closed",
		"/", "/dev", "/users", "/TMP", "/var", "/system/volumes/data/users",
	) {
		out, err := exec.Command("/bin/realpath", path).Output()
		must(t, err)
		want := strings.TrimSuffix(string(out), "\n")
		if got, err := canonicalize(path); err != nil || got != want {
			t.Errorf("%q: got %q (%v), want %q", path, got, err, want)
		}
	}
}

// Two spellings that differ in case are one project on a case-insensitive
// volume: one lock file, and a nested acquire is free.
func TestCaseSpellingsShareTheLock(t *testing.T) {
	root := t.TempDir()
	upper, lower := filepath.Join(root, "Proj"), filepath.Join(root, "proj")
	must(t, os.Mkdir(upper, 0o755))
	if _, err := os.Stat(lower); err != nil {
		t.Skip("case-sensitive volume")
	}
	if a, b := Project(upper).LockPath(), Project(lower).LockPath(); a != b {
		t.Errorf("%q and %q", a, b)
	}
	outer, err := Acquire("outer", Project(upper))
	must(t, err)
	defer outer.Release()
	inner, err := AcquireTimeout("nested", 200*time.Millisecond, Project(lower))
	must(t, err)
	inner.Release()
}
