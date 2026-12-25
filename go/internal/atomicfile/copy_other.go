//go:build !windows && !darwin

package atomicfile

// Copy is std::fs::copy: content and permissions, nothing else.
func Copy(from, to string) error { return copyBytes(from, to) }
