package format

import "io/fs"

// As in Rust, which only checks the link count on unix.
func hardLinked(fs.FileInfo) bool { return false }
