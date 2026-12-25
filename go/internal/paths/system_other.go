//go:build !windows

package paths

import (
	"os"
	"path/filepath"
	"syscall"
)

// Errno is the system error the Rust build reports; Go invents none here.
func Errno(errno syscall.Errno) syscall.Errno { return errno }

// ReadFile is std::fs::read.
func ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

// WriteFile is std::fs::write.
func WriteFile(path string, data []byte) error { return os.WriteFile(path, data, 0o666) }

// Writable is the error an in-place write of an existing file would start with.
func Writable(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return file.Close()
}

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
