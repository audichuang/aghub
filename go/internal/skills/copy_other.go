//go:build !windows && !darwin

package skills

// copyFile is std::fs::copy: content and permissions, nothing else.
func copyFile(from, to string) error { return copyBytes(from, to) }
