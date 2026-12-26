package lock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"github.com/audichuang/aghub/go/internal/paths"
)

// Kind is the Display text of the Rust std::io::ErrorKind an error carries.
type Kind string

const (
	KindNotFound         Kind = "entity not found"
	KindPermissionDenied Kind = "permission denied"
	KindAlreadyExists    Kind = "entity already exists"
	KindWouldBlock       Kind = "operation would block"
	KindInvalidData      Kind = "invalid data"
	KindIsDirectory      Kind = "is a directory"
	KindNotDirectory     Kind = "not a directory"
	KindStorageFull      Kind = "no storage space"
	KindReadOnly         Kind = "read-only filesystem or storage medium"
	KindOther            Kind = "other error"
	// What Rust calls a system error it has no name for, e.g. a Windows sharing
	// violation: "other" is only for errors the program makes itself.
	KindUncategorized Kind = "uncategorized error"
)

// Error is an I/O error spelled the way the Rust build prints it.
type Error struct {
	Kind Kind
	Msg  string
	err  error
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) Unwrap() error { return e.err }

// IOError respells err as Rust's io::Error does: "Permission denied (os error 13)".
func IOError(err error) *Error {
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	out := &Error{Kind: kindOf(err), Msg: err.Error(), err: err}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if native := paths.Errno(errno); native != errno {
			errno, out.Kind = native, KindPermissionDenied
		}
		text := errno.Error()
		if text != "" && text[0] >= 'a' && text[0] <= 'z' {
			text = string(text[0]-'a'+'A') + text[1:]
		}
		out.Msg = fmt.Sprintf("%s (os error %d)", text, int(errno))
	}
	return out
}

func kindOf(err error) Kind {
	switch {
	case errors.Is(err, paths.ErrNotUTF8):
		return KindInvalidData
	case errors.Is(err, fs.ErrNotExist):
		return KindNotFound
	case errors.Is(err, fs.ErrPermission):
		return KindPermissionDenied
	case errors.Is(err, fs.ErrExist):
		return KindAlreadyExists
	case errors.Is(err, syscall.EISDIR):
		return KindIsDirectory
	case errors.Is(err, syscall.ENOTDIR):
		return KindNotDirectory
	case errors.Is(err, syscall.ENOSPC):
		return KindStorageFull
	case errors.Is(err, syscall.EROFS):
		return KindReadOnly
	case errors.As(err, new(syscall.Errno)):
		return KindUncategorized
	}
	return KindOther
}

// Warnf reports a fail-open read, as the Rust CLI's logger prints a warning.
var Warnf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "warning: "+format+"\n", args...)
}
