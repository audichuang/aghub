package lock

// Canonicalize is std::fs::canonicalize, with each name as the volume stores it.
func Canonicalize(path string) (string, error) { return canonicalize(path) }
