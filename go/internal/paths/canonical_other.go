//go:build !darwin && !windows

package paths

import "path/filepath"

// Canonicalize is std::fs::canonicalize.
func Canonicalize(path string) (string, error) { return filepath.EvalSymlinks(absolute(path)) }
