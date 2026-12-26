// Package git ports crates/git: source parsing, credential handling and the
// fetch backends (shallow git / GitHub REST). Where the Rust crate used gix this
// package runs the system git executable.
//
// KNOWN DIFFERENCES from Rust, accepted because no real source looks like this:
//   - an empty authority such as git://@
//   - tab, CR or LF inside a shorthand
//   - invalid punycode such as xn--a
//   - the lowercase of U+0130
package git

import (
	"errors"
	"strings"
	"syscall"
)

// ErrorKind mirrors the variants of the Rust GitError enum.
type ErrorKind int

const (
	KindIO ErrorKind = iota
	KindCloneFailed
	KindInvalidURL
	KindURLParse
	KindTempDirFailed
	KindNotHTTPS
	KindDestination
	// KindRestFallback is the only kind the REST backend raises for transient,
	// unsupported or not-GitHub conditions; callers fall back to git on it.
	KindRestFallback
)

// Error is the error type of this package.
type Error struct {
	Kind ErrorKind
	Msg  string
	Path string // KindDestination only
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindIO:
		return "IO error: " + e.Msg
	case KindCloneFailed:
		return "Git clone failed: " + e.Msg
	case KindInvalidURL:
		return "Invalid URL: " + e.Msg
	case KindURLParse:
		return "URL parse error: " + e.Msg
	case KindTempDirFailed:
		return "Failed to create temp directory: " + e.Msg
	case KindNotHTTPS:
		return "Not an HTTPS URL: " + e.Msg
	case KindDestination:
		return "Clone destination error at " + e.Path + ": " + e.Msg
	default:
		return "GitHub REST unavailable, fall back to git: " + e.Msg
	}
}

// IsRestFallback reports whether err asks the caller to fall back to git.
func IsRestFallback(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == KindRestFallback
}

func cloneFailed(msg string) error {
	return &Error{Kind: KindCloneFailed, Msg: RedactURLUserinfo(msg)}
}

// invalidURL and notHTTPS redact as a SOURCE: callers hand them the raw string,
// which may be a scheme-less user:secret@host:path.
func invalidURL(url string) error {
	return &Error{Kind: KindInvalidURL, Msg: RedactSourceCredentials(url)}
}

func notHTTPS(url string) error {
	return &Error{Kind: KindNotHTTPS, Msg: RedactSourceCredentials(url)}
}

func restFallback(msg string) error {
	return &Error{Kind: KindRestFallback, Msg: RedactURLUserinfo(msg)}
}

func destinationError(path, reason string) error {
	return &Error{Kind: KindDestination, Path: path, Msg: RedactURLUserinfo(reason)}
}

// DiskFull reads the words, because git's own errors are only text.
func DiskFull(err error) bool {
	text := strings.ToLower(err.Error())
	return errors.Is(err, syscall.ENOSPC) || strings.Contains(text, "no space left on device") ||
		strings.Contains(text, "not enough space on the disk") || strings.Contains(text, "out of diskspace")
}
