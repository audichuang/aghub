// Package keyring reads and writes the OS credential store without cgo, with
// the item layout of the Rust build's keyring-core stores, so either build reads
// what the other wrote. Error texts are keyring-core's.
package keyring

import (
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"
)

// ErrNotFound means there is no such item.
var ErrNotFound = errors.New("No matching credential found")

// Error is a failed keyring call. Unavailable means the backend itself could
// not be used (locked, no session, ...), not that the data is wrong.
type Error struct {
	Unavailable bool
	message     string
}

func (e *Error) Error() string { return e.message }

func platformFailure(cause string) *Error {
	return &Error{true, "Platform failure: " + cause}
}

func noAccess(cause string) *Error {
	return &Error{true, "Couldn't access platform storage: " + cause}
}

var errBadEncoding = &Error{false, "Password data is not valid UTF-8"}

// Keyring is an open credential store.
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
	Close()
}

func text(secret []byte) (string, error) {
	if !utf8.Valid(secret) {
		return "", errBadEncoding
	}
	return string(secret), nil
}

// instantiated is the store id in the Rust crates' debug output: DebugStore and
// DebugEntry are what they print for a store and an entry.
func instantiated(crateVersion string) string {
	now := strconv.FormatFloat(float64(time.Now().UnixNano())/1e9, 'f', -1, 64)
	return fmt.Sprintf("Crate version %s, Instantiated at %s", crateVersion, now)
}
