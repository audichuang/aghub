package paths

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	shGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
	coTaskMemFree        = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree")
	getFinalPathName     = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

	knownFolderIDs = [...]syscall.GUID{
		folderProfile: {Data1: 0x5E6C858F, Data2: 0x0E22, Data3: 0x4760,
			Data4: [8]byte{0x9A, 0xFE, 0xEA, 0x33, 0x17, 0xB6, 0x71, 0x73}},
		folderRoamingAppData: {Data1: 0x3EB685DB, Data2: 0x65F9, Data3: 0x4CF6,
			Data4: [8]byte{0xA0, 0x3A, 0xE3, 0xEF, 0x65, 0x72, 0x9F, 0x3D}},
		folderLocalAppData: {Data1: 0xF1B32785, Data2: 0x6FBA, Data3: 0x4FCF,
			Data4: [8]byte{0x9D, 0x55, 0x7B, 0x8E, 0x7F, 0x15, 0x70, 0x91}},
	}
)

const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

// ReadFile is std::fs::read. Unlike os.ReadFile it shares delete, so a reader
// does not block the write that renames a new file over this one, and it asks
// for no backup semantics: a directory, or a junction whose target is gone, is
// denied, and an enabled backup privilege opens nothing the ACL refuses.
func ReadFile(path string) ([]byte, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err == nil {
		var h syscall.Handle
		h, err = syscall.CreateFile(name, syscall.GENERIC_READ, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			file := os.NewFile(uintptr(h), path)
			defer file.Close()
			return io.ReadAll(file)
		}
	}
	return nil, &fs.PathError{Op: "open", Path: path, Err: err}
}

// isDevice reports whether a path ending in a device name (CON, NUL.txt)
// answers Stat with the device, where Rust's Path::exists, which opens the file,
// says no. Without it `add skills --name con` took the device for a skill.
func isDevice(path string) bool {
	if !reservedName(filepath.Base(path)) {
		return false
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := syscall.CreateFile(name, 0, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(h)
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(h, &info) != nil
}

func reservedName(base string) bool {
	stem, _, _ := strings.Cut(base, ".")
	switch stem = strings.ToUpper(strings.TrimRight(stem, " ")); stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	digit, ok := strings.CutPrefix(stem, "COM")
	if !ok {
		digit, ok = strings.CutPrefix(stem, "LPT")
	}
	return ok && len([]rune(digit)) == 1 && strings.ContainsAny(digit, "0123456789¹²³")
}

// knownFolder is what the `dirs` crate asks: USERPROFILE and APPDATA do not
// override it.
func knownFolder(f folder) string {
	var p *uint16
	hr, _, _ := shGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&knownFolderIDs[f])), 0, 0, uintptr(unsafe.Pointer(&p)))
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	if hr != 0 {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// listError is why std could not list dir. std lists with FindFirstFile, which
// through a file link leading to a directory answers ERROR_DIRECTORY (nothing
// there), while opening dir says "access denied".
func listError(dir string, err error) error {
	pattern, e := syscall.UTF16PtrFromString(Join(dir, "*"))
	if e != nil {
		return err
	}
	var data syscall.Win32finddata
	h, e := syscall.FindFirstFile(pattern, &data)
	if e == nil {
		syscall.FindClose(h)
	}
	// Only this answer replaces Go's: a long path fails here for other reasons.
	if e == errDirectory {
		return &fs.PathError{Op: "open", Path: dir, Err: e}
	}
	return err
}

// Errno turns the errno Go invents on Windows for a denied write to a directory
// back into the system code the Rust build reports.
func Errno(errno syscall.Errno) syscall.Errno {
	if errno == syscall.EISDIR {
		return syscall.ERROR_ACCESS_DENIED
	}
	return errno
}

// absolute is std::path::absolute, which on Windows also collapses "..".
func absolute(path string) string {
	if full, err := syscall.FullPath(path); err == nil {
		return full
	}
	return path
}

// Canonicalize is std::fs::canonicalize: it follows junctions, which
// filepath.EvalSymlinks does not, and returns the \\?\ form.
func Canonicalize(path string) (string, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := syscall.CreateFile(name, 0, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	for size := 512; ; {
		buf := make([]uint16, size)
		n, _, err := getFinalPathName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		switch {
		case n == 0:
			return "", err
		case int(n) < len(buf):
			return syscall.UTF16ToString(buf[:n]), nil
		}
		size = int(n) + 1
	}
}
