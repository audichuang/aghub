package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// std::path's rules, which path/filepath does not follow: nothing here cleans
// "..", which would name another directory after a symlink.

// component is one of Path::components: name is path[start:end].
type component struct {
	name       string
	start, end int
}

func isSeparator(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(byte(r)) }

func components(path string) []component {
	var out []component
	start := len(filepath.VolumeName(path))
	if start > 0 {
		out = append(out, component{path[:start], 0, start})
	}
	relative := true
	if start < len(path) && os.IsPathSeparator(path[start]) {
		out = append(out, component{string(os.PathSeparator), start, start + 1})
		relative = false
	}
	first := start
	for i := start; i <= len(path); i++ {
		if i < len(path) && !os.IsPathSeparator(path[i]) {
			continue
		}
		if name := path[start:i]; name != "" && (name != "." || relative && start == first) {
			out = append(out, component{name, start, i})
		}
		start = i + 1
	}
	return out
}

// Components is Path::components: separators collapse and "." disappears except
// as the first name of a relative path. A volume and the root are names too.
func Components(path string) []string {
	var out []string
	for _, c := range components(path) {
		out = append(out, c.name)
	}
	return out
}

// Parent is Path::parent as written, "" when there is none.
func Parent(path string) string {
	all := components(path)
	if len(all) < 2 || os.IsPathSeparator(all[len(all)-1].name[0]) {
		return ""
	}
	return path[:all[len(all)-2].end]
}

// FileName is Path::file_name, "" when there is none.
func FileName(path string) string {
	all := components(path)
	if len(all) == 0 {
		return ""
	}
	switch last := all[len(all)-1]; {
	case last.name == ".", last.name == "..", os.IsPathSeparator(last.name[0]), last.end == len(filepath.VolumeName(path)):
		return ""
	default:
		return last.name
	}
}

// StripPrefix is Path::strip_prefix: what follows base in path, as written.
func StripPrefix(path, base string) (rest string, ok bool) {
	p, b := components(path), components(base)
	if len(b) > len(p) {
		return "", false
	}
	for i, want := range b {
		// The drive letter compares without case.
		if got := p[i].name; got != want.name && !(i == 0 && runtime.GOOS == "windows" && strings.EqualFold(got, want.name)) {
			return "", false
		}
	}
	if len(b) == len(p) {
		return "", true
	}
	return path[p[len(b)].start:p[len(p)-1].end], true
}

// Within is Path::starts_with: whole components.
func Within(path, root string) bool {
	_, ok := StripPrefix(path, root)
	return ok
}

// Same is Path's ==: by component, asking the filesystem nothing.
func Same(a, b string) bool {
	rest, ok := StripPrefix(a, b)
	return ok && rest == ""
}

// SameFile compares two existing files by identity, not spelling. A hard link is
// the same file, except on Windows, as in Rust.
func SameFile(a, b string) bool {
	if runtime.GOOS == "windows" {
		x, errA := Canonicalize(a)
		y, errB := Canonicalize(b)
		return errA == nil && errB == nil && x == y
	}
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// IsDir is Path::is_dir (follows symlinks).
func IsDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ErrNotUTF8 is what fs::read_to_string says about other bytes.
var ErrNotUTF8 = errors.New("stream did not contain valid UTF-8")

// ReadText is fs::read_to_string.
func ReadText(path string) (string, error) {
	data, err := ReadFile(path)
	if err == nil && !utf8.Valid(data) {
		err = ErrNotUTF8
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// MkdirAll is fs::create_dir_all: a file in the way of the last component
// reports mkdir's "File exists", where os.MkdirAll says "not a directory".
func MkdirAll(path string) error {
	if path == "" {
		return nil
	}
	err := os.Mkdir(path, 0o777)
	if parent := Parent(path); errors.Is(err, fs.ErrNotExist) && parent != "" {
		if err := MkdirAll(parent); err != nil {
			return err
		}
		err = os.Mkdir(path, 0o777)
	}
	if err != nil && IsDir(path) {
		return nil
	}
	return err
}

var nativeForm = strings.NewReplacer(`\\?\UNC\`, `\\`, `\\?\`, "", "/", `\`)

// Native spells the paths in text for people: on Windows with `\` only and no
// \\?\ prefix, elsewhere as they are. Never for what is stored or read back.
func Native(text string) string {
	if runtime.GOOS != "windows" {
		return text
	}
	return nativeForm.Replace(text)
}

// Shown is a location for people: Native, with the home as "~". Expand reads it
// back.
func Shown(path string) string {
	path = Native(path)
	if home := Home(); home != "" {
		if rest, ok := StripPrefix(path, Native(home)); ok {
			return "~" + string(os.PathSeparator) + rest
		}
	}
	return path
}

// Expand reads a path a user or a client gave: a leading "~" is the home.
func Expand(path string) string {
	home := Home()
	if rest, ok := StripPrefix(path, "~"); ok && home != "" {
		return Join(home, rest)
	}
	return path
}
