package skill

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// join appends name without cleaning base, as Rust's PathBuf::join does.
func join(base, name string) string {
	if base == "" || os.IsPathSeparator(base[len(base)-1]) {
		return base + name
	}
	return base + string(os.PathSeparator) + name
}

// components splits a path as Rust's Path::components does: separators collapse
// and "." disappears except as the first name of a relative path.
func components(path string) []string {
	var out []string
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	if rest != "" && os.IsPathSeparator(rest[0]) {
		out = append(out, volume+string(os.PathSeparator))
	} else if volume != "" {
		out = append(out, volume)
	}
	start := 0
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) && !os.IsPathSeparator(rest[i]) {
			continue
		}
		if part := rest[start:i]; part != "" && (part != "." || len(out) == 0 && start == 0) {
			out = append(out, part)
		}
		start = i + 1
	}
	return out
}

// fileName is Rust's Path::file_name, "" when there is none.
func fileName(path string) string {
	parts := components(path)
	if len(parts) == 0 {
		return ""
	}
	last := parts[len(parts)-1]
	if last == "." || last == ".." || strings.HasSuffix(last, string(os.PathSeparator)) || last == filepath.VolumeName(path) {
		return ""
	}
	return last
}

// stripPrefix is Rust's Path::strip_prefix: the components of path after base.
func stripPrefix(path, base string) ([]string, bool) {
	p, b := components(path), components(base)
	if len(b) > len(p) {
		return nil, false
	}
	for i := range b {
		if p[i] != b[i] {
			return nil, false
		}
	}
	return p[len(b):], true
}

// lossy is Rust's String::from_utf8_lossy: one U+FFFD per ill-formed
// subsequence, not per byte or per run.
func lossy(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		if r, size := utf8.DecodeRuneInString(s[i:]); r != utf8.RuneError || size > 1 {
			out.WriteString(s[i : i+size])
			i += size
			continue
		}
		out.WriteRune(utf8.RuneError)
		want, low, high := 1, byte(0x80), byte(0xBF)
		switch c := s[i]; {
		case c >= 0xC2 && c <= 0xDF:
			want = 2
		case c >= 0xE0 && c <= 0xEF:
			want = 3
			if c == 0xE0 {
				low = 0xA0
			} else if c == 0xED {
				high = 0x9F
			}
		case c >= 0xF0 && c <= 0xF4:
			want = 4
			if c == 0xF0 {
				low = 0x90
			} else if c == 0xF4 {
				high = 0x8F
			}
		}
		n := 1
		for ; n < want && i+n < len(s) && s[i+n] >= low && s[i+n] <= high; n++ {
			low, high = 0x80, 0xBF
		}
		i += n
	}
	return out.String()
}

// readDir lists dir in the order the filesystem returns it, as Rust does; the
// order decides which of two same-named skills discovery keeps.
func readDir(dir string) ([]os.DirEntry, error) {
	if err := findable(dir); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
