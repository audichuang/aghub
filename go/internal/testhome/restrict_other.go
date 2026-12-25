//go:build !windows

package testhome

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Restrict takes access to path away: no owner read bit in mode means it cannot
// be read or listed, no owner write bit that a file cannot be changed, or that a
// folder cannot gain or lose entries. A mode with both gives the access back.
func Restrict(t testing.TB, path string, mode os.FileMode) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root ignores mode bits")
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Unrestrict(path) })
}

// Unrestrict gives the owner back everything at and under path.
func Unrestrict(path string) {
	filepath.WalkDir(path, func(p string, d fs.DirEntry, _ error) error {
		if d == nil || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, err := os.Lstat(p); err == nil {
			own := os.FileMode(0o600)
			if info.IsDir() {
				own = 0o700
			}
			os.Chmod(p, info.Mode().Perm()|own)
		}
		return nil
	})
}
