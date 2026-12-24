//go:build !darwin && !windows

package lock

import "path/filepath"

func canonicalize(path string) (string, error) { return filepath.EvalSymlinks(path) }
