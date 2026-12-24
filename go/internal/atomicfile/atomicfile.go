// Package atomicfile rewrites a file so that a crash or a full disk leaves the
// old content whole.
package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// TempError is a failure to create or write the temporary file.
type TempError struct {
	Name string
	Err  error
}

func (e *TempError) Error() string { return e.Err.Error() }
func (e *TempError) Unwrap() error { return e.Err }

// Replace writes content to a new file beside path, syncs it and renames it over
// path. keep is the file being replaced, whose mode and extended attributes
// carry over, or nil for a new file, created with perm. check, if set, gets the
// finished temporary file just before the rename.
func Replace(path string, content []byte, keep fs.FileInfo, perm fs.FileMode, check func(temp string) error) (err error) {
	if keep != nil {
		perm = 0o600 // nobody else may read it before it has its real mode
	}
	dir, _ := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	dir = strings.TrimRight(dir, "/"+string(os.PathSeparator))
	var tmp *os.File
	var name string
	for {
		name = dir + string(os.PathSeparator) + ".tmp" + randomSuffix()
		tmp, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return &TempError{name, err}
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if keep != nil {
		if err := tmp.Chmod(keep.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)); err != nil {
			return err
		}
	}
	if _, err := tmp.Write(content); err != nil {
		return &TempError{name, err}
	}
	if keep != nil {
		copyAttributes(path, name)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if check != nil {
		if err := check(name); err != nil {
			return err
		}
	}
	return os.Rename(name, path)
}

// randomSuffix is six alphanumerics, the tempfile crate's shape.
func randomSuffix() string {
	const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var b [6]byte
	for i := range b {
		b[i] = alnum[rand.IntN(len(alnum))]
	}
	return string(b[:])
}

// WriteFile is os.WriteFile without its window of a truncated file: a link stays
// a link and an existing file keeps its mode, extended attributes and owner.
// Where a rename cannot do that (the folder takes no new file, another owner,
// hard links, not a regular file) it writes in place, as before.
func WriteFile(path string, content []byte, perm fs.FileMode) error {
	target, err := lock.Canonicalize(path)
	if errors.Is(err, fs.ErrNotExist) {
		// A dangling link is written through; there is no old content to lose.
		if _, lstat := os.Lstat(path); errors.Is(lstat, fs.ErrNotExist) {
			if err := Replace(path, content, nil, perm, nil); !errors.Is(err, fs.ErrPermission) {
				return err
			}
		}
		return os.WriteFile(path, content, perm)
	}
	if err != nil {
		return os.WriteFile(path, content, perm)
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return os.WriteFile(path, content, perm)
	}
	// Refuse what an in-place write refuses, a read-only file for one.
	file, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	file.Close()
	// A rename would leave the other names of a hard-linked file on the old text.
	if hardLinked(target, info) {
		return inPlace(target, content)
	}
	err = Replace(target, content, info, perm, func(temp string) error { return giveOwner(info, temp) })
	var rename *os.LinkError
	switch {
	case runtime.GOOS == "windows" && errors.As(err, &rename):
		// Writing in place under the program holding it could tear the file.
		return fmt.Errorf("cannot replace %s, close the program that has it open and retry: %s", target, model.IOMessage(err))
	// EBUSY: a file that is itself a mount point, as in a container.
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EBUSY):
		return inPlace(target, content)
	}
	return err
}

// WriteTarget is WriteFile for the files Rust renames over: as with a rename, a
// read-only file is no obstacle. A link that cannot be written through is an
// error; Rust replaces such a link.
func WriteTarget(path string, content []byte, perm fs.FileMode) error {
	err := WriteFile(path, content, perm)
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	target, gone := lock.Canonicalize(path)
	if gone != nil {
		return err
	}
	info, gone := os.Stat(target)
	if gone != nil || !info.Mode().IsRegular() {
		return err
	}
	return Replace(target, content, info, perm, func(temp string) error { return giveOwner(info, temp) })
}

// inPlace overwrites target and, when that fails, writes the old content back.
func inPlace(target string, content []byte) error {
	old, readErr := os.ReadFile(target)
	err := os.WriteFile(target, content, 0o666)
	if err != nil && readErr == nil {
		if restore := os.WriteFile(target, old, 0o666); restore != nil {
			return fmt.Errorf("%w (restoring the previous content also failed)", err)
		}
	}
	return err
}
