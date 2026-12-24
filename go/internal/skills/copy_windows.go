package skills

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var copyFileEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileExW")

// copyFile is std::fs::copy: CopyFileExW keeps the attributes, the write time
// and the alternate streams.
func copyFile(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if ok, _, err := copyFileEx.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(target)), 0, 0, 0, 0); ok == 0 {
		return err
	}
	return nil
}

// copyXattrs and copyOwner have nothing to add to copyFile here.
func copyXattrs(_, _ string) {}

func copyOwner(_, _ string) error { return nil }

// held reports that another process's open handle refused a rename.
func held(err error) bool { return errors.Is(err, windows.ERROR_SHARING_VIOLATION) }

// hardLinked reports whether path's file has another name.
func hardLinked(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks > 1
}
