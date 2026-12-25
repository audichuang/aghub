// Package paths resolves directories exactly as the Rust CLI does (the `dirs`
// crate plus PathBuf semantics). Printed paths must match byte for byte, so
// joining here never cleans the result.
package paths

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// DataDirEnv overrides the app data dir.
const DataDirEnv = "AGHUB_DATA_DIR"

// ReadFile is std::fs::read. Windows cannot open a directory there
// (ERROR_ACCESS_DENIED), while Go opens it and fails on the read with
// "Incorrect function".
func ReadFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil && runtime.GOOS == "windows" {
		// std is refused at a junction itself, even one whose target is missing,
		// where Go follows it and finds nothing.
		if info, statErr := os.Stat(path); statErr == nil && info.IsDir() || isJunction(path) {
			err = &fs.PathError{Op: "open", Path: path, Err: syscall.Errno(5)}
		}
	}
	return data, err
}

// folder is a Windows known folder.
type folder int

const (
	folderProfile folder = iota
	folderRoamingAppData
	folderLocalAppData
)

// FoldersFromEnv makes the Windows known folders follow USERPROFILE. Only tests
// set it: the Known Folder API ignores every variable, so nothing else keeps
// them out of the real profile.
var FoldersFromEnv bool

func windowsFolder(f folder) string {
	if !FoldersFromEnv {
		return knownFolder(f)
	}
	home := os.Getenv("USERPROFILE")
	switch f {
	case folderRoamingAppData:
		return Join(home, `AppData\Roaming`)
	case folderLocalAppData:
		return Join(home, `AppData\Local`)
	}
	return home
}

// Home is the user's home directory, "" when there is none.
func Home() string {
	if runtime.GOOS == "windows" {
		return windowsFolder(folderProfile)
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// ConfigDir is dirs::config_dir.
func ConfigDir() string {
	switch runtime.GOOS {
	case "windows":
		return windowsFolder(folderRoamingAppData)
	case "darwin":
		return underHome("Library/Application Support")
	}
	return xdgDir("XDG_CONFIG_HOME", ".config")
}

// DataDir is dirs::data_dir.
func DataDir() string {
	switch runtime.GOOS {
	case "windows", "darwin":
		return ConfigDir()
	}
	return xdgDir("XDG_DATA_HOME", ".local/share")
}

// DataLocalDir is dirs::data_local_dir.
func DataLocalDir() string {
	if runtime.GOOS == "windows" {
		return windowsFolder(folderLocalAppData)
	}
	return DataDir()
}

func xdgDir(env, fallback string) string {
	if v := os.Getenv(env); filepath.IsAbs(v) {
		return v
	}
	return underHome(fallback)
}

func underHome(rel string) string {
	if h := Home(); h != "" {
		return Join(h, rel)
	}
	return ""
}

// AppDataDir is the ONE app data root: $AGHUB_DATA_DIR, else DataDir()/aghub.
// Every surface must use this.
func AppDataDir() string {
	if dir, ok := os.LookupEnv(DataDirEnv); ok {
		return dir
	}
	base := DataDir()
	if base == "" {
		base = os.TempDir()
	}
	return Join(base, "aghub")
}

// Join is PathBuf::join: an absolute elem replaces base, otherwise it is
// appended as written (no cleaning, no separator rewriting), except onto a
// Windows \\?\ path.
func Join(base, elem string) string {
	switch {
	case filepath.IsAbs(elem):
		return elem
	case runtime.GOOS == "windows" && elem != "" && strings.HasPrefix(base, verbatimPrefix):
		return joinVerbatim(base, elem)
	case base == "":
		return elem
	case os.IsPathSeparator(base[len(base)-1]):
		return base + elem
	}
	return base + string(os.PathSeparator) + elem
}

const verbatimPrefix = `\\?\`

// joinVerbatim is PathBuf::push onto a \\?\ path, which Windows takes literally
// ("/" is no separator there, ".." no parent): std rebuilds it from the parts.
// canonicalize returns that spelling, so every path from a lock or a git tree,
// "/"-joined as they are, lands on one.
func joinVerbatim(base, elem string) string {
	sep := func(r rune) bool { return r == '/' || r == '\\' }
	parts := strings.FieldsFunc(base[len(verbatimPrefix):], func(r rune) bool { return r == '\\' })
	// The prefix no ".." removes: "C:", or "UNC", server and share.
	prefix := 1
	if len(parts) > 0 && parts[0] == "UNC" {
		prefix = 3
	}
	prefix = min(prefix, len(parts))
	if sep(rune(elem[0])) {
		parts = parts[:prefix]
	}
	for _, part := range strings.FieldsFunc(elem, sep) {
		switch part {
		case ".":
		case "..":
			if len(parts) > prefix {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, part)
		}
	}
	out := verbatimPrefix + strings.Join(parts, `\`)
	if len(parts) == 1 && strings.HasSuffix(parts[0], ":") {
		out += `\` // the drive's root
	}
	return out
}

// Getwd is the physical working directory. os.Getwd prefers $PWD, which keeps
// symlinks that the Rust CLI would have resolved.
func Getwd() (string, error) {
	return syscall.Getwd()
}

// ReadDir lists dir in the order the OS returns it, which is what the Rust
// build sees: ties between same-named resources are broken by it.
func ReadDir(dir string) ([]os.DirEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, listError(dir, err)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		err = listError(dir, err)
	}
	return entries, err
}

// NotADirectory is std's ErrorKind::NotADirectory: ENOTDIR, or on Windows
// ERROR_DIRECTORY.
func NotADirectory(err error) bool {
	return errors.Is(err, syscall.ENOTDIR) || runtime.GOOS == "windows" && errors.Is(err, errDirectory)
}

// "The directory name is invalid".
const errDirectory = syscall.Errno(267)

// FindProjectRoot walks up from start to the first directory holding a skills
// lock or one of the agents' project markers. "" when there is none.
func FindProjectRoot(start string, markers []string) string {
	for dir := start; ; {
		if info, err := os.Stat(Join(dir, "skills-lock.json")); err == nil && info.Mode().IsRegular() {
			return dir
		}
		if slices.ContainsFunc(markers, func(m string) bool { return Exists(Join(dir, m)) }) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// RemoveDirAll is std::fs::remove_dir_all: it takes entries in the directory's
// own order and stops at the first that stays, so a removal that fails leaves
// what Rust leaves. os.RemoveAll goes on to delete the rest, and on ext4, where
// that order is a hash of the names, the difference shows.
func RemoveDirAll(path string) error {
	info, err := os.Lstat(path)
	if err == nil && info.IsDir() {
		var entries []os.DirEntry
		entries, err = ReadDir(path)
		for _, e := range entries {
			if err = RemoveDirAll(Join(path, e.Name())); err != nil {
				return err
			}
		}
	}
	if err == nil {
		err = os.Remove(path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Exists is Path::exists (follows symlinks).
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil && !isDevice(path)
}

// ResolveExisting resolves the longest existing prefix through the filesystem
// (so ".." after a symlink means what the OS says) and treats only the rest
// lexically. Use it, never filepath.Clean, to compare two paths.
func ResolveExisting(path string) string {
	abs := absolute(path)
	volume := filepath.VolumeName(abs)
	parts := strings.FieldsFunc(abs[len(volume):], func(r rune) bool {
		return r < 0x80 && os.IsPathSeparator(byte(r))
	})
	root := volume
	if len(abs) > len(volume) && os.IsPathSeparator(abs[len(volume)]) {
		root += string(os.PathSeparator)
	}
	for split := len(parts); split >= 0; split-- {
		prefix := root + strings.Join(parts[:split], string(os.PathSeparator))
		resolved, err := Canonicalize(prefix)
		if err != nil {
			continue
		}
		return applyLexically(resolved, parts[split:])
	}
	return applyLexically(root, parts)
}

func applyLexically(out string, parts []string) string {
	for _, part := range parts {
		switch part {
		case ".":
		case "..":
			out = filepath.Dir(out)
		default:
			out = Join(out, part)
		}
	}
	return out
}
