package parity

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A project whose skills-lock.json is past MAX_PATH. The Rust build renames the
// lock into place with MoveFileExW on the plain path, which stops there even
// with LongPathsEnabled, so on Windows it installs the skill and then fails;
// the Go build writes the lock. That is the one difference allowed here.
func TestLongProjectLock(t *testing.T) {
	base := tempBase(t)
	one := func(name, bin string) (result, bool) {
		s := newSandbox(t, base, name)
		defer s.wipe()
		dir := s.Project
		// Under 258, the longest working directory Windows starts a process in.
		for len(dir) < 250 {
			dir = filepath.Join(dir, strings.Repeat("p", min(40, max(1, 250-len(dir)-1))))
		}
		s.mkdir(filepath.Join(dir, ".git"))
		s.mkdir(filepath.Join(dir, ".claude"))
		source(s)
		s.Dir = dir
		r := s.exec(bin, "-p", "add", "skills", "--from", filepath.Join(s.Root, "src", "pk"))
		_, err := os.Stat(filepath.Join(dir, "skills-lock.json"))
		r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
		return r, err == nil
	}
	want, wantLock := one("o", oracleBin)
	got, gotLock := one("g", goBin)
	t.Logf("oracle exit %d, lock %t: %s\ngo exit %d, lock %t: %s", want.code, wantLock, want.stderr, got.code, gotLock, got.stderr)
	if runtime.GOOS == "windows" && strings.Contains(want.stderr, "Failed to update skill lock") {
		if got.code != 0 || !gotLock {
			t.Errorf("where Rust cannot write the lock, Go must: exit %d, lock %t", got.code, gotLock)
		}
		return
	}
	if got != want || gotLock != wantLock {
		t.Errorf("differs from the oracle\n--- oracle %+v\n--- go %+v", want, got)
	}
}
