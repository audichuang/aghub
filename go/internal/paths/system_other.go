//go:build !windows

package paths

import (
	"os"
	"path/filepath"
	"syscall"
)

// Errno is the system error the Rust build reports; Go invents none here.
func Errno(errno syscall.Errno) syscall.Errno { return errno }

func listError(_ string, err error) error { return err }

// ReadFile is std::fs::read.
func ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// Rename is os.Rename: nobody's open file is in its way here.
func Rename(from, to string) error { return os.Rename(from, to) }

// Device names are a Windows matter.
func isDevice(string) bool { return false }

// Known folders exist on Windows only; callers check runtime.GOOS first.
func knownFolder(folder) string { return "" }

func absolute(path string) string {
	if !filepath.IsAbs(path) {
		if wd, err := Getwd(); err == nil {
			return Join(wd, path)
		}
	}
	return path
}

// Canonicalize is std::fs::canonicalize.
func Canonicalize(path string) (string, error) { return filepath.EvalSymlinks(path) }
