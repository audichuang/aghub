package model

import (
	"errors"
	"fmt"
	"syscall"

	"github.com/audichuang/aghub/go/internal/paths"
)

// Wire error codes, the vocabulary shared with the HTTP API. Never rename one.
const (
	CodeCLI                      = "CLI_ERROR" // anything unclassified
	CodeResourceNotFound         = "RESOURCE_NOT_FOUND"
	CodeResourceExists           = "RESOURCE_EXISTS"
	CodeConfigNotFound           = "CONFIG_NOT_FOUND"
	CodeUnsupportedOperation     = "UNSUPPORTED_OPERATION"
	CodeValidationFailed         = "VALIDATION_FAILED"
	CodeInvalidConfig            = "INVALID_CONFIG"
	CodeManagedResource          = "MANAGED_RESOURCE"
	CodeJSONParse                = "JSON_PARSE_ERROR"
	CodeSkillLock                = "SKILL_LOCK_ERROR"
	CodeIO                       = "IO_ERROR"
	CodeMutationLockBusy         = "SKILL_MUTATION_LOCK_BUSY" // the only retryable one
	CodeSourceChangedDuringFetch = "SKILL_SOURCE_CHANGED_DURING_FETCH"
	CodeSkillRenamedInSource     = "SKILL_RENAMED_IN_SOURCE"
	CodeRenameTargetExists       = "RENAME_TARGET_EXISTS"
	CodeSkillPathNotFound        = "SKILL_PATH_NOT_FOUND"
	CodeSkillLockEntryNotFound   = "SKILL_LOCK_ENTRY_NOT_FOUND"
	CodeSourceFetchFailed        = "SOURCE_FETCH_FAILED"
	CodeKeychainUnavailable      = "KEYCHAIN_UNAVAILABLE"
	CodeSkillSourceViewStale     = "SKILL_SOURCE_VIEW_STALE"
	CodeSkillSourceMismatch      = "SKILL_SOURCE_MISMATCH"
	CodeInvalidScope             = "INVALID_SCOPE"
	CodeMissingParam             = "MISSING_PARAM"
	CodeSkillNotInstalled        = "SKILL_NOT_INSTALLED"
	CodeSkillTargetOutOfTree     = "SKILL_TARGET_OUT_OF_TREE"
	CodeSkillParseFailed         = "SKILL_PARSE_FAILED"
	CodeSkillUpdateConflict      = "SKILL_UPDATE_CONFLICT"
	CodeSkillSync                = "SKILL_SYNC_ERROR"
	CodeRootSkillTooLarge        = "ROOT_SKILL_TOO_LARGE"
)

// RejectedTargetReader is a reader of a kept path.
type RejectedTargetReader struct {
	Agent   string `json:"agent"`
	Managed bool   `json:"managed"`
}

// RejectedTarget is a target refused during preflight.
type RejectedTarget struct {
	Agent   string                 `json:"agent"`
	Reason  string                 `json:"reason"`
	Kind    *string                `json:"kind,omitempty"`
	Path    *string                `json:"path,omitempty"`
	Readers []RejectedTargetReader `json:"readers,omitzero"`
}

// Error is a failure with a wire code. Errors without one report CLI_ERROR.
type Error struct {
	Code     string
	Message  string
	Rejected []RejectedTarget
}

func (e *Error) Error() string { return e.Message }

// Retryable reports whether the same request can succeed unchanged.
func (e *Error) Retryable() bool { return e.Code == CodeMutationLockBusy }

// ContextError is a failure with what was being attempted, one link of a chain.
type ContextError struct {
	Context string
	Cause   error
}

func (e *ContextError) Error() string { return e.Context + ": " + e.Cause.Error() }
func (e *ContextError) Unwrap() error { return e.Cause }

func newError(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// The constructors below reproduce the Rust ConfigError messages.

func ResourceNotFound(kind, name string) *Error {
	return newError(CodeResourceNotFound, "Resource not found: %s '%s'", kind, name)
}

func ResourceExists(kind, name string) *Error {
	return newError(CodeResourceExists, "Resource already exists: %s '%s'", kind, name)
}

func ConfigNotFound(path string) *Error {
	return newError(CodeConfigNotFound, "Configuration file not found: %s", path)
}

func ValidationFailed(msg string) *Error {
	return newError(CodeValidationFailed, "Agent validation failed: %s", msg)
}

func Unsupported(msg string) *Error {
	return newError(CodeUnsupportedOperation, "Unsupported operation for agent: %s", msg)
}

func InvalidConfig(msg string) *Error {
	return newError(CodeInvalidConfig, "Invalid configuration: %s", msg)
}

func ManagedResource(msg string) *Error { return newError(CodeManagedResource, "%s", msg) }

func JSONParse(msg string) *Error { return newError(CodeJSONParse, "JSON parsing error: %s", msg) }

func SkillLock(err error) *Error {
	return newError(CodeSkillLock, "Failed to update skill lock: %s", IOMessage(err))
}

func IOError(err error) *Error { return newError(CodeIO, "IO error: %s", IOMessage(err)) }

// IOMessage renders an OS error the way Rust's io::Error does:
// "Permission denied (os error 13)", without Go's "open <path>:" prefix.
func IOMessage(err error) string {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err.Error()
	}
	errno = paths.Errno(errno)
	return fmt.Sprintf("%s (os error %d)", errnoText(errno), int(errno))
}
