//go:build !windows

package lock

import (
	"os"
	"testing"
)

// denyRead takes read access to path away until the returned func runs.
func denyRead(t *testing.T, path string) func() {
	t.Helper()
	must(t, os.Chmod(path, 0))
	restore := func() { os.Chmod(path, 0o644) }
	t.Cleanup(restore)
	return restore
}
