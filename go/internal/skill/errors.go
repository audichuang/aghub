package skill

import (
	"fmt"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// ErrorKind classifies an Error.
type ErrorKind int

// Kinds of Error, in the order of the Rust enum.
const (
	ErrIO ErrorKind = iota
	ErrZip
	ErrParse
	ErrValidation
	ErrMissingSkillMD
	ErrInvalidFormat
	ErrNotFound
	ErrPath
)

var errorPrefix = [...]string{
	ErrIO: "IO error: ", ErrZip: "ZIP error: ", ErrParse: "Parse error: ", ErrValidation: "Validation failed: ",
	ErrInvalidFormat: "Invalid format: ", ErrNotFound: "Skill not found: ", ErrPath: "Path error: ",
}

// Error is what parsing and packaging return.
type Error struct {
	Kind ErrorKind
	// Detail is the message without its prefix; the path for ErrMissingSkillMD.
	Detail string
	err    error
}

func (e *Error) Error() string {
	if e.Kind == ErrMissingSkillMD {
		return "SKILL.md not found in " + paths.Native(e.Detail)
	}
	return errorPrefix[e.Kind] + e.Detail
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.err }

func failf(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Detail: fmt.Sprintf(format, args...)}
}

func ioError(err error) *Error {
	return &Error{Kind: ErrIO, Detail: lock.IOError(err).Msg, err: err}
}

func zipError(err error) *Error { return &Error{Kind: ErrZip, Detail: err.Error(), err: err} }
