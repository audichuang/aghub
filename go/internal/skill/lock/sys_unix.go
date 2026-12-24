//go:build unix

package lock

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes the same lock Rust's File::try_lock does: flock(2).
func tryLock(f *os.File) (bool, error) {
	for {
		switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, syscall.EINTR):
			return false, err
		}
	}
}

func profileDir() string { return "" }
