package paths

import (
	"encoding/binary"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Canonicalize is std::fs::canonicalize, realpath(3): unlike EvalSymlinks it gives
// each name as stored, so on a case-insensitive volume two spellings of one
// directory agree.
func Canonicalize(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(absolute(path))
	if err != nil {
		return "", err
	}
	stored := "/"
	for _, name := range strings.FieldsFunc(resolved, func(r rune) bool { return r == '/' }) {
		if real, ok := storedName(Join(stored, name)); ok {
			name = real
		}
		stored = Join(stored, name)
	}
	return stored, nil
}

// storedName asks getattrlist(2) for ATTR_CMN_NAME. The whole path at once
// (ATTR_CMN_FULLPATH) would turn /System/Volumes/Data/Users into /Users, which
// realpath does not.
func storedName(path string) (string, bool) {
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return "", false
	}
	request := struct {
		count, _                       uint16
		common, volume, dir, file, ext uint32
	}{count: 5, common: 1}
	var reply [4 + 8 + 1024]byte // total length, then {offset, length} of the name
	if _, _, errno := syscall.Syscall6(syscall.SYS_GETATTRLIST, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&request)), uintptr(unsafe.Pointer(&reply)), unsafe.Sizeof(reply), 0, 0); errno != 0 {
		return "", false
	}
	start := 4 + int(int32(binary.LittleEndian.Uint32(reply[4:]))) // relative to its own field
	end := start + int(binary.LittleEndian.Uint32(reply[8:])) - 1  // the length counts the NUL
	if start < 12 || end <= start || end > len(reply) {
		return "", false
	}
	return string(reply[start:end]), true
}
