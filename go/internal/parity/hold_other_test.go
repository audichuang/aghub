//go:build !windows

package parity

import (
	"io"
	"os"
)

// Only Windows lets a handle block others, so exclusive means nothing here.
func holdFile(path string, _ bool) (io.Closer, error) { return os.Open(path) }
