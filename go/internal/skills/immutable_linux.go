package skills

import "golang.org/x/sys/unix"

// immutable reports a chattr +i or +a.
func immutable(path string) bool {
	var info unix.Statx_t
	return unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, 0, &info) == nil &&
		info.Attributes&(unix.STATX_ATTR_IMMUTABLE|unix.STATX_ATTR_APPEND) != 0
}
