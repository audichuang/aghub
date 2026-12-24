//go:build !windows

package parity

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// xattrs lists the extended attributes of path, without the one macOS itself
// stamps on what a program writes.
func xattrs(path string) string {
	names := make([]byte, 4096)
	size, err := unix.Listxattr(path, names)
	if err != nil {
		return ""
	}
	var out []string
	for name := range strings.SplitSeq(strings.TrimRight(string(names[:size]), "\x00"), "\x00") {
		if name == "" || name == "com.apple.provenance" {
			continue
		}
		value := make([]byte, 4096)
		size, _ := unix.Getxattr(path, name, value)
		out = append(out, fmt.Sprintf(" %s=%q", name, value[:max(size, 0)]))
	}
	slices.Sort(out)
	return strings.Join(out, "")
}

func setXattr(t *testing.T, path string) {
	t.Helper()
	if err := unix.Setxattr(path, "user.k", []byte("v"), 0); err != nil {
		t.Skip("no extended attributes here: ", err)
	}
}
