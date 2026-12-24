package lock

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLock takes the same lock Rust's File::try_lock does: LockFileEx over the
// whole u64 range. The handle must have been opened read+write (an append-only
// one cannot be locked, see docs/history/skill.md).
func tryLock(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, ^uint32(0), ^uint32(0), &windows.Overlapped{})
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION), errors.Is(err, windows.ERROR_IO_PENDING):
		return false, nil
	}
	return false, err
}

// profileDir is the known folder the dirs crate asks for, not %USERPROFILE%.
func profileDir() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Profile, 0)
	if err != nil {
		return ""
	}
	return dir
}
