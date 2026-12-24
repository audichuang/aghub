package lock

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// canonicalize asks the system for the final path, as Rust does: unlike
// EvalSymlinks it also follows junctions and substituted drives. The \\?\
// prefix Rust keeps is dropped, so that results compare with ordinary paths.
func canonicalize(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", &os.PathError{Op: "canonicalize", Path: path, Err: err}
		}
		if int(n) < len(buf) {
			break
		}
		buf = make([]uint16, n)
	}
	final := windows.UTF16ToString(buf)
	if share, ok := strings.CutPrefix(final, `\\?\UNC\`); ok {
		return `\\` + share, nil
	}
	return strings.TrimPrefix(final, `\\?\`), nil
}
