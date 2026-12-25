package lock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
