package atomicfile

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

func hardLinked(path string, _ fs.FileInfo) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks > 1
}

func giveOwner(fs.FileInfo, string) error { return nil }

// copyAttributes keeps a hidden or system file one.
// shortcut: alternate data streams and an explicit ACL are not carried over.
func copyAttributes(from, to string) {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return
	}
	if attributes, err := windows.GetFileAttributes(source); err == nil {
		_ = windows.SetFileAttributes(target, attributes)
	}
}
