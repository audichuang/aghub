package lock

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/paths"
)

const (
	globalLockFile = ".skill-lock.json"
	localLockFile  = "skills-lock.json"
)

// join appends name without cleaning base, as Rust's PathBuf::join does: a
// lexical ".." removal would name another directory after a symlink.
func join(base, name string) string { return paths.Join(base, name) }

// GlobalPath is $XDG_STATE_HOME/skills/.skill-lock.json when that variable is
// set, else ~/.agents/.skill-lock.json.
func GlobalPath() string {
	if state, ok := os.LookupEnv("XDG_STATE_HOME"); ok {
		return join(join(state, "skills"), globalLockFile)
	}
	return join(join(homeDir(), ".agents"), globalLockFile)
}

// homeDir is paths.Home, "." when there is none.
func homeDir() string {
	if home := paths.Home(); home != "" {
		return home
	}
	return "."
}

// LocalPath is the project lock of root; an empty root means the working directory.
func LocalPath(root string) string { return join(projectDir(root), localLockFile) }

func projectDir(root string) string {
	if root != "" {
		return root
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// loadForModify returns the parsed file, or (nil, nil) when there is nothing to
// lose: no file, or an empty one. Everything unprovable is an error, so a
// rewrite never drops entries it could not read. The error names the file, never
// its path.
func loadForModify[T any](path, label string, decode func([]byte) (*T, error)) (*T, error) {
	content, err := paths.ReadText(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		Warnf("skill lock %s is unreadable: %v", paths.Native(path), IOError(err))
		kind := IOError(err).Kind
		return nil, &Error{Kind: kind, err: err, Msg: "the skill lock file " + label +
			" exists but could not be read (" + string(kind) + "); refusing to overwrite it"}
	}
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	file, err := decode([]byte(content))
	if err != nil {
		Warnf("skill lock %s is not valid JSON: %v", paths.Native(path), err)
		return nil, &Error{Kind: KindInvalidData, err: err, Msg: "the skill lock file " + label +
			" is not valid JSON; refusing to overwrite it. Resolve it (unresolved merge conflict?) and retry."}
	}
	return file, nil
}

// forReading restates a fail-closed error for a read-only caller.
func forReading(label string, err error) error {
	kind := IOError(err).Kind
	return &Error{Kind: kind, err: err, Msg: "the skill lock file " + label +
		" exists but could not be read (" + string(kind) +
		"); its contents cannot be reported. Resolve it (unresolved merge conflict?) and retry."}
}

// EnsureWritable is the preflight for a caller that writes files before it
// writes the lock. An empty projectRoot skips the project lock.
func EnsureWritable(global bool, projectRoot string) error {
	if global {
		if _, err := loadForModify(GlobalPath(), globalLockFile, decodeGlobal); err != nil {
			return err
		}
	}
	if projectRoot != "" {
		if _, err := loadForModify(LocalPath(projectRoot), localLockFile, decodeLocal); err != nil {
			return err
		}
	}
	return nil
}

// atPath names the temp file that could not be created or written by its
// absolute path, as Rust's tempfile does; its other steps fail without a name.
func atPath(err error) error {
	var failed *fs.PathError
	if !errors.As(err, &failed) {
		return err
	}
	path := failed.Path
	if !filepath.IsAbs(path) {
		if cwd, err := paths.Getwd(); err == nil {
			path = paths.Join(cwd, path)
		}
	}
	own := IOError(err)
	own.Msg += " at path " + jsonc.Quote(paths.Native(path))
	return own
}

// AtomicWrite writes content to a unique temp file beside path, syncs it and
// renames it over path, keeping an existing file's mode (else 0644).
func AtomicWrite(path string, content []byte) (err error) {
	defer func() {
		if err != nil {
			err = IOError(err)
		}
	}()
	dir := cmp.Or(paths.Parent(path), ".")
	if err := paths.MkdirAll(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, fmt.Sprintf(".lock-aghub-%d-*", os.Getpid())) // see skills.sweep
	if err != nil {
		return atPath(err)
	}
	defer func() {
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		return atPath(err)
	}
	if runtime.GOOS != "windows" {
		mode := fs.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := tmp.Chmod(mode); err != nil {
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return paths.Rename(tmp.Name(), path)
}
