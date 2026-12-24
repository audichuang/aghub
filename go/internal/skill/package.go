package skill

import (
	"archive/zip"
	"compress/bzip2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// What Pack leaves out.
var (
	excludeDirs     = []string{"__pycache__", "node_modules", ".git", ".svn", ".hg"} // any level
	rootExcludeDirs = []string{"evals", "tests", "test"}
	excludeSuffixes = []string{".pyc", ".pyo", ".class", ".o", ".obj"}
	excludeFiles    = []string{".DS_Store", "Thumbs.db", "desktop.ini"}
)

func excluded(path, name string, atRoot bool) bool {
	if !utf8.ValidString(name) {
		name = ""
	}
	if slices.Contains(excludeFiles, name) ||
		slices.ContainsFunc(excludeSuffixes, func(s string) bool { return strings.HasSuffix(name, s) }) {
		return true
	}
	return isDir(path) && (slices.Contains(excludeDirs, name) || atRoot && slices.Contains(rootExcludeDirs, name))
}

// Pack writes skillDir into the .skill/.zip file output. Entry names start with
// the folder name.
func Pack(skillDir, output string) error {
	if !exists(skillDir) {
		return failf(ErrNotFound, "Skill directory not found: %s", skillDir)
	}
	if !isDir(skillDir) {
		return failf(ErrInvalidFormat, "Not a directory: %s", skillDir)
	}
	if !exists(join(skillDir, "SKILL.md")) {
		return &Error{Kind: ErrMissingSkillMD, Detail: skillDir}
	}
	if dir := parentDir(output); dir != "" {
		if err := lock.MkdirAll(dir); err != nil {
			return ioError(err)
		}
	}
	file, err := os.Create(output)
	if err != nil {
		return ioError(err)
	}
	defer file.Close()
	z := zip.NewWriter(file)

	drop := len(components(skillDir))
	if drop > 0 {
		drop--
	}
	var walk func(dir string, atRoot bool) error
	walk = func(dir string, atRoot bool) error {
		entries, err := readDir(dir)
		if err != nil {
			return nil // unreadable directories are skipped
		}
		for _, e := range entries {
			path := join(dir, e.Name())
			// An excluded directory drops only its own entry: the Rust walk does
			// not prune, so what is inside it is still packed.
			if !excluded(path, e.Name(), atRoot) {
				if err := addEntry(z, path, lossy(strings.Join(components(path)[drop:], "/"))); err != nil {
					return err
				}
			}
			if e.IsDir() {
				if err := walk(path, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(skillDir, true); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return ioError(err)
	}
	if err := file.Close(); err != nil {
		return ioError(err)
	}
	return nil
}

// addEntry adds one file or directory; symlinks are followed, as in Rust.
func addEntry(z *zip.Writer, path, name string) error {
	name = strings.ReplaceAll(name, `\`, "/")
	switch {
	case isFile(path):
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0o644)
		w, err := z.CreateHeader(header)
		if err != nil {
			return zipError(err)
		}
		f, err := os.Open(path)
		if err != nil {
			return ioError(err)
		}
		defer f.Close()
		if _, err := io.Copy(w, f); err != nil {
			return ioError(err)
		}
	case isDir(path):
		header := &zip.FileHeader{Name: strings.TrimSuffix(name, "/") + "/"}
		header.SetMode(os.ModeDir | 0o755)
		if _, err := z.CreateHeader(header); err != nil {
			return zipError(err)
		}
	}
	return nil
}

// parentDir is the parent of path as written (filepath.Dir would fold "..").
func parentDir(path string) string {
	i := len(path)
	for i > 0 && os.IsPathSeparator(path[i-1]) {
		i--
	}
	for i > 0 && !os.IsPathSeparator(path[i-1]) {
		i--
	}
	// A trailing separator would make mkdir report ENOTDIR on a file.
	for i > 1 && os.IsPathSeparator(path[i-1]) {
		i--
	}
	return path[:i]
}

const cp437High = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0"

// decodeName reads an entry name as UTF-8, else as CP437.
func decodeName(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	high := []rune(cp437High)
	var out strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x80 {
			out.WriteByte(raw[i])
		} else {
			out.WriteRune(high[raw[i]-0x80])
		}
	}
	return out.String()
}

type archiveEntry struct {
	name string // decoded
	file *zip.File
}

// openArchive lists the entries of path. Entries with identical raw names
// collapse as in the Rust zip crate: the last one, at the first one's position.
func openArchive(path string) ([]archiveEntry, io.Closer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, ioError(err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, ioError(err)
	}
	r, err := zip.NewReader(f, info.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		f.Close()
		return nil, nil, zipError(err)
	}
	r.RegisterDecompressor(12, func(in io.Reader) io.ReadCloser { return io.NopCloser(bzip2.NewReader(in)) })
	var entries []archiveEntry
	index := map[string]int{}
	for _, file := range r.File {
		entry := archiveEntry{decodeName(file.Name), file}
		if i, ok := index[file.Name]; ok {
			entries[i] = entry
			continue
		}
		index[file.Name] = len(entries)
		entries = append(entries, entry)
	}
	return entries, f, nil
}

// mangledName turns an entry name into a relative path that cannot leave the
// destination: "/" and "\" separate, "..", "." and roots are dropped, as are
// drive and UNC prefixes.
func mangledName(name string, windows bool) string {
	if i := strings.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' })
	if len(name) >= 2 && strings.Trim(name[:2], `/\`) == "" {
		parts = parts[min(2, len(parts)):] // UNC server and share
	}
	var out []string
	for _, part := range parts {
		for len(part) >= 2 && part[1] == ':' && (part[0]|0x20) >= 'a' && (part[0]|0x20) <= 'z' {
			part = part[2:]
		}
		if part == "" || part == "." || part == ".." {
			continue
		}
		if windows {
			part = windowsName(part)
		}
		out = append(out, part)
	}
	return strings.Join(out, "/")
}

// windowsName makes one component writable on Windows.
func windowsName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) || r < 0x20 || r == 0x7F {
			return '-'
		}
		return r
	}, s)
	trim := func(s string) string {
		if t := strings.TrimRight(s, ". "); t != "" {
			return t
		}
		return "_"
	}
	unreserve := func(s string) string {
		if reservedDeviceName(s) {
			return "_" + s
		}
		return s
	}
	s = unreserve(trim(s))
	if units := utf16.Encode([]rune(s)); len(units) > 255 {
		n := 255
		if utf16.IsSurrogate(rune(units[n-1])) && units[n-1] < 0xDC00 {
			n--
		}
		s = unreserve(trim(string(utf16.Decode(units[:n]))))
	}
	return s
}

func reservedDeviceName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " ."))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$", "CONFIG$":
		return true
	}
	rest, ok := strings.CutPrefix(stem, "COM")
	if !ok {
		rest, ok = strings.CutPrefix(stem, "LPT")
	}
	return ok && utf8.RuneCountInString(rest) == 1 && strings.ContainsAny(rest, "123456789¹²³⁴⁵⁶⁷⁸⁹")
}

// Unpack extracts a .skill/.zip file into outputDir.
func Unpack(skillFile, outputDir string) error {
	if !exists(skillFile) {
		return failf(ErrNotFound, "Skill file not found: %s", skillFile)
	}
	if err := lock.MkdirAll(outputDir); err != nil {
		return ioError(err)
	}
	entries, closer, err := openArchive(skillFile)
	if err != nil {
		return err
	}
	defer closer.Close()

	// Refuse before writing anything: two entries landing on one path would let
	// the second silently overwrite the first.
	seen := map[string]bool{}
	for _, e := range entries {
		rel := mangledName(e.name, runtime.GOOS == "windows")
		if seen[rel] {
			return failf(ErrInvalidFormat, "two archive entries extract to the same path: %s", filepath.FromSlash(rel))
		}
		seen[rel] = true
	}
	for _, e := range entries {
		out := join(outputDir, filepath.FromSlash(mangledName(e.name, runtime.GOOS == "windows")))
		if strings.HasSuffix(e.name, "/") {
			if err := lock.MkdirAll(out); err != nil {
				return ioError(err)
			}
			continue
		}
		if dir := parentDir(out); dir != "" && !exists(dir) {
			if err := lock.MkdirAll(dir); err != nil {
				return ioError(err)
			}
		}
		if err := extract(e.file, out); err != nil {
			return err
		}
	}
	return nil
}

func extract(file *zip.File, out string) error {
	in, err := file.Open()
	if err != nil {
		return zipError(err)
	}
	defer in.Close()
	f, err := os.Create(out)
	if err != nil {
		return ioError(err)
	}
	defer f.Close()
	if _, err := io.Copy(f, in); err != nil {
		return ioError(err)
	}
	if err := f.Close(); err != nil {
		return ioError(err)
	}
	return nil
}

func isSkillMD(name string) bool {
	return strings.HasSuffix(name, "SKILL.md") || strings.HasSuffix(name, "skill.md")
}

// findArchiveSkillMD returns the text and name of the first SKILL.md entry.
func findArchiveSkillMD(path string, entries []archiveEntry) (content, name string, err error) {
	for _, e := range entries {
		if !isSkillMD(e.name) {
			continue
		}
		in, err := e.file.Open()
		if err != nil {
			return "", "", zipError(err)
		}
		defer in.Close()
		data, err := io.ReadAll(in)
		if err != nil {
			return "", "", ioError(err)
		}
		if !utf8.Valid(data) {
			return "", "", failf(ErrIO, "stream did not contain valid UTF-8")
		}
		return string(data), e.name, nil
	}
	return "", "", &Error{Kind: ErrMissingSkillMD, Detail: path}
}

// ReadSkillMD reads SKILL.md from a .skill/.zip file without extracting it.
func ReadSkillMD(skillFile string) (string, error) {
	if !exists(skillFile) {
		return "", failf(ErrNotFound, "Skill file not found: %s", skillFile)
	}
	entries, closer, err := openArchive(skillFile)
	if err != nil {
		return "", err
	}
	defer closer.Close()
	content, _, err := findArchiveSkillMD(skillFile, entries)
	return content, err
}

// ParseSkillFile parses a .skill or .zip package.
func ParseSkillFile(path string) (Skill, error) {
	if !exists(path) {
		return Skill{}, failf(ErrNotFound, "Skill file not found: %s", path)
	}
	entries, closer, err := openArchive(path)
	if err != nil {
		return Skill{}, err
	}
	defer closer.Close()
	content, name, err := findArchiveSkillMD(path, entries)
	if err != nil {
		return Skill{}, err
	}
	s, err := ParseSkillMD(content)
	if err != nil {
		return Skill{}, err
	}
	s.Source = Source{SourceSkillFile, path}

	prefix := name[:max(strings.LastIndexByte(name, '/'), 0)]
	if prefix = strings.TrimRight(prefix, "/"); prefix != "" {
		prefix += "/"
	}
	for _, e := range entries {
		rel, ok := strings.CutPrefix(e.name, prefix)
		if !ok || strings.HasSuffix(e.name, "/") {
			continue
		}
		switch {
		case strings.HasPrefix(rel, "scripts/"):
			s.Scripts = append(s.Scripts, rel)
		case strings.HasPrefix(rel, "references/"):
			s.References = append(s.References, rel)
		case strings.HasPrefix(rel, "assets/"):
			s.Assets = append(s.Assets, rel)
		}
	}
	return s, nil
}
