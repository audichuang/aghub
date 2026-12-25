//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Port of a_cross_scope_transfer_reads_the_source_entry_under_its_lock. Another
// open file excludes this process from a flock as another process would.
func TestCarryReadsTheSourceEntryUnderItsLock(t *testing.T) {
	s := carryEnv(t)
	s.held(t, s.a, "mover", github(nil))
	path := lock.Project(s.a).LockPath()
	mkdir(t, filepath.Dir(path))
	other, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(s.a, "skills-lock.json")
	repointed := strings.ReplaceAll(read(lockPath), "owner/repo", "repointed/repo")
	go func() {
		time.Sleep(500 * time.Millisecond)
		os.WriteFile(lockPath, []byte(repointed), 0o644)
		other.Close()
	}()
	mustCarry(t, "mover", s.a, s.b, model.Cursor)
	if e := lock.ReadLocal(s.b).Skills["mover"]; e.Source != "repointed/repo" {
		t.Errorf("read the entry before its lock was held: %+v", e)
	}
}
