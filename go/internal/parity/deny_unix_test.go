//go:build !windows

package parity

import "os"

// deny leaves path with mode until the sandbox is done.
func (s *sandbox) deny(path string, mode os.FileMode) {
	s.t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		s.t.Fatal(err)
	}
	s.restore(func() { os.Chmod(path, info.Mode().Perm()) })
}
