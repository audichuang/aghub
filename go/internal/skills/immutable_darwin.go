package skills

import "golang.org/x/sys/unix"

// immutable reports what Finder calls "Locked", and the other flags like it.
func immutable(path string) bool {
	var info unix.Stat_t
	return unix.Lstat(path, &info) == nil &&
		info.Flags&(unix.UF_IMMUTABLE|unix.UF_APPEND|unix.SF_IMMUTABLE|unix.SF_APPEND) != 0
}
