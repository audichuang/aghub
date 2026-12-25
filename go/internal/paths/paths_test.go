package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestJoinKeepsPathsAsWritten(t *testing.T) {
	sep := string(os.PathSeparator)
	for _, c := range [][3]string{
		{"a", "b/c", "a" + sep + "b/c"},
		{"a" + sep, "b", "a" + sep + "b"},
		{"a//./x", "..", "a//./x" + sep + ".."},
		{"", "agents/skills", "agents/skills"},
		{"a", "", "a" + sep},
	} {
		if got := Join(c[0], c[1]); got != c[2] {
			t.Errorf("Join(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// The Windows-only branch of Join, checked on every OS: what std's PathBuf::push
// does to a \\?\ path.
func TestJoinVerbatim(t *testing.T) {
	for _, c := range [][3]string{
		{`\\?\C:\a`, "skills/b/SKILL.md", `\\?\C:\a\skills\b\SKILL.md`},
		{`\\?\C:\a\`, `b\c`, `\\?\C:\a\b\c`},
		{`\\?\C:\a\b`, "./c//../d/", `\\?\C:\a\b\d`},
		{`\\?\C:\a`, "../../..", `\\?\C:\`},
		{`\\?\C:\`, "a", `\\?\C:\a`},
		{`\\?\C:\a\b`, "/x", `\\?\C:\x`},
		{`\\?\UNC\host\share\a`, "../../b", `\\?\UNC\host\share\b`},
	} {
		if got := joinVerbatim(c[0], c[1]); got != c[2] {
			t.Errorf("joinVerbatim(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// The middle entry cannot go: what precedes it in the directory's order is
// deleted and what follows stays.
func TestRemoveDirAllStopsAtTheFirstLeftover(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "f"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(dir, entries[2].Name())
	if runtime.GOOS == "windows" { // an open file has no delete sharing
		f, err := os.Open(filepath.Join(stuck, "f"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
	} else {
		if err := os.Chmod(stuck, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(stuck, 0o755)
	}
	if err := RemoveDirAll(dir); err == nil {
		t.Fatal("the leftover was not reported")
	}
	for i, e := range entries {
		if got, want := Exists(filepath.Join(dir, e.Name())), i >= 2; got != want {
			t.Errorf("entry %d (%s) exists = %t, want %t", i, e.Name(), got, want)
		}
	}
}

func TestResolveExistingFollowsSymlinkBeforeDotDot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "real", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "inner"), filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	base, err := Canonicalize(root) // \\?\ form on Windows
	if err != nil {
		t.Fatal(err)
	}
	sep := string(os.PathSeparator)
	// std::path::absolute collapses ".." before the filesystem sees it on Windows.
	dotdot := filepath.Join(base, "real", "missing", "leaf")
	if runtime.GOOS == "windows" {
		dotdot = filepath.Join(base, "missing", "leaf")
	}
	for in, want := range map[string]string{
		root + sep + "link" + sep + ".." + sep + "missing" + sep + "leaf": dotdot,
		root + sep + "link" + sep + "missing":                             filepath.Join(base, "real", "inner", "missing"),
	} {
		if got := ResolveExisting(in); got != want {
			t.Errorf("ResolveExisting(%q) = %q, want %q", in, got, want)
		}
	}
}

// What std::path answers for the same strings.
func TestPathRules(t *testing.T) {
	type row struct{ path, parent, name string }
	rows := []row{
		{"/a/b", "/a", "b"}, {"/a//b/", "/a", "b"}, {"/a/./b/.", "/a", "b"}, {"/a", "/", "a"}, {"/", "", ""}, {"", "", ""},
		{"a", "", "a"}, {"./a", ".", "a"}, {".", "", ""}, {"a/..", "a", ""}, {"a/../b", "a/..", "b"}, {"..", "", ""},
	}
	if runtime.GOOS == "windows" {
		rows = append(rows, []row{
			{`C:\a/b\c`, `C:\a/b`, "c"}, {`C:\a`, `C:\`, "a"}, {`C:\`, "", ""}, {`C:a`, "C:", "a"}, {"C:", "", ""},
			{`\\?\C:\a\b`, `\\?\C:\a`, "b"}, {`\\h\s\a`, `\\h\s\`, "a"}, {`\\h\s\`, "", ""},
			{`\\?\UNC\h\s\a\b`, `\\?\UNC\h\s\a`, "b"},
		}...)
	}
	for _, c := range rows {
		if got := Parent(c.path); got != c.parent {
			t.Errorf("Parent(%q) = %q, want %q", c.path, got, c.parent)
		}
		if got := FileName(c.path); got != c.name {
			t.Errorf("FileName(%q) = %q, want %q", c.path, got, c.name)
		}
	}
	type prefix struct {
		path, base, rest string
		ok               bool
	}
	prefixes := []prefix{
		{"/h/u/x//y", "/h/u", "x//y", true}, {"/h/u/./x/", "/h/u/", "x", true}, {"/h/user2/x", "/h/u", "", false},
		{"/h/u", "/h/u/.", "", true}, {"rel/x", "/rel", "", false}, {"./x", "x", "", false}, {"/h", "/h/u", "", false},
	}
	if runtime.GOOS == "windows" {
		prefixes = append(prefixes, []prefix{
			{`c:\u/a\b`, `C:\u`, `a\b`, true}, {`C:\U\a`, `C:\u`, "", false}, {`\\?\C:\u\a`, `C:\u`, "", false},
		}...)
	}
	for _, c := range prefixes {
		if rest, ok := StripPrefix(c.path, c.base); rest != c.rest || ok != c.ok {
			t.Errorf("StripPrefix(%q, %q) = %q, %v", c.path, c.base, rest, ok)
		}
		if got := Within(c.path, c.base); got != c.ok {
			t.Errorf("Within(%q, %q) = %v", c.path, c.base, got)
		}
		if got := Same(c.path, c.base); got != (c.ok && c.rest == "") {
			t.Errorf("Same(%q, %q) = %v", c.path, c.base, got)
		}
	}
}

func TestReadTextRefusesOtherBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("\xff"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadText(path); err != ErrNotUTF8 {
		t.Error(err)
	}
}

func TestShownAndExpand(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "al")) // the Windows home is the profile
	home, sep := Home(), string(os.PathSeparator)
	marker := Join(Join(home, ".claude/skills"), "a")
	shown := "~" + sep + filepath.FromSlash(".claude/skills/a")
	if got := Shown(marker); got != shown {
		t.Errorf("Shown(%q) = %q, want %q", marker, got, shown)
	}
	if other := home + "ice" + sep + "x"; Shown(other) != other {
		t.Errorf("Shown(%q) = %q", other, Shown(other))
	}
	if got := Expand(Shown(marker)); filepath.Clean(got) != filepath.Clean(marker) {
		t.Errorf("round trip: %q", got)
	}
	// "~/" is also what an older desktop client sends back on Windows.
	if got := Expand("~/.claude/x"); got != Join(home, ".claude/x") {
		t.Error(got)
	}
	for _, path := range []string{"~x", "a/~/x", "/x", ""} {
		if got := Expand(path); got != path {
			t.Errorf("Expand(%q) = %q", path, got)
		}
	}
	rows := map[string]string{"/a//b/": "/a//b/"}
	if runtime.GOOS == "windows" {
		rows = map[string]string{
			"\\\\?\\C:\\a/b": "C:\\a\\b", "\\\\?\\UNC\\h\\s\\a": "\\\\h\\s\\a", ".a/b": ".a\\b",
		}
		if got := Shown("\\\\?\\" + home + "\\a"); got != "~\\a" {
			t.Error(got)
		}
	}
	for path, want := range rows {
		if got := Native(path); got != want {
			t.Errorf("Native(%q) = %q, want %q", path, got, want)
		}
	}
}
