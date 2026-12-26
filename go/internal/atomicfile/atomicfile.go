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
	"github.com/audichuang/aghub/go/internal/paths"
)

// ErrHeld is in WriteFile's error when another program has the file open in a
// way that refuses a replacement.
var ErrHeld = errors.New("close the program that has it open and retry")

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
		name = dir + string(os.PathSeparator) + tempPrefix() + randomSuffix()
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
		if tmp, err = carryStreams(path, tmp); err != nil {
			return err
		}
		if err := tmp.Chmod(keep.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)); err != nil {
			return err
		}
		// Before the content, which may hold a key that only an access list
		// keeps from others.
		if err := copyAttributes(path, keep, name); err != nil {
			return err
		}
	}
	if _, err := tmp.Write(content); err != nil {
		return &TempError{name, err}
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
	return paths.Rename(name, path)
}

// tempPrefix names a file that is never the only copy of anything, and its
// owner: skills.sweep removes those of processes that are gone.
func tempPrefix() string { return fmt.Sprintf(".tmp-aghub-%d-", os.Getpid()) }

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
	target, err := paths.Canonicalize(path)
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
	if err := writable(target); err != nil {
		return err
	}
	// A rename would leave the other names of a hard-linked file on the old text.
	if HardLinked(target, info) {
		return inPlace(target, content)
	}
	err = swapIn(target, info, content)
	var refused *os.LinkError
	switch {
	// The folder is held, not the file, so nobody reads a half-written one.
	case folderHeld(err):
		return inPlace(target, content)
	case runtime.GOOS == "windows" && errors.As(err, &refused):
		// Writing in place under the program holding it could tear the file.
		return fmt.Errorf("cannot replace %s, %w: %s", paths.Native(target), ErrHeld, model.IOMessage(err))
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
	target, gone := paths.Canonicalize(path)
	if gone != nil {
		return err
	}
	info, gone := os.Stat(target)
	if gone != nil || !info.Mode().IsRegular() {
		return err
	}
	return Replace(target, content, info, perm, func(temp string) error { return giveOwner(info, temp) })
}

// swapIn renames a copy of target holding content over it. Only a copy carries
// everything the file has, on Windows its alternate streams for one.
func swapIn(target string, info fs.FileInfo, content []byte) error {
	temp, err := beside(target, tempPrefix())
	if err != nil {
		return err
	}
	defer os.Remove(temp) // gone already after the rename
	if err := clone(target, temp); err != nil {
		return err
	}
	// A refusal sends the caller to the in-place write: the owner must not change.
	if err := giveOwner(info, temp); err != nil {
		return err
	}
	if err := copyAttributes(target, info, temp); err != nil {
		return err
	}
	if err := overwrite(temp, content); err != nil {
		return err
	}
	return paths.Rename(temp, target)
}

// inPlace keeps the old content in a file beside target until the new one is on
// disk, and puts it back when the write fails.
func inPlace(target string, content []byte) error {
	old, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	// Not tempPrefix: while target is being written this is the only whole copy.
	backup, err := beside(target, ".tmp")
	switch {
	case err == nil:
		if err := overwrite(backup, old); err != nil {
			os.Remove(backup)
			return err
		}
	case !errors.Is(err, fs.ErrPermission): // a folder that takes no new file
		return err
	}
	if err := overwrite(target, content); err != nil {
		if overwrite(target, old) != nil && backup != "" {
			return fmt.Errorf("%w; the previous content is kept in %s", err, paths.Native(backup))
		}
		os.Remove(backup)
		return err
	}
	os.Remove(backup)
	return nil
}

// beside creates an empty private file in target's folder.
func beside(target, prefix string) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(target), prefix+"*")
	if err != nil {
		return "", err
	}
	return file.Name(), file.Close()
}

// overwrite replaces the content of an existing file and waits for the disk.
func overwrite(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return file.Close()
}
