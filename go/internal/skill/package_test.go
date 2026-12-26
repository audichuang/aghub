package skill

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

func writeZip(t *testing.T, entries ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.skill")
	f, err := os.Create(path)
	must(t, err)
	defer f.Close()
	z := zip.NewWriter(f)
	for i := 0; i < len(entries); i += 2 {
		w, err := z.Create(entries[i])
		must(t, err)
		_, err = w.Write([]byte(entries[i+1]))
		must(t, err)
	}
	must(t, z.Close())
	return path
}

func entryNames(t *testing.T, path string) []string {
	t.Helper()
	entries, err := openArchive(path)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.name)
	}
	slices.Sort(names)
	return names
}

func TestPackAndUnpack(t *testing.T) {
	dir := testSkillDir(t, "test-skill")
	out := filepath.Join(t.TempDir(), "nested", "test-skill.skill")
	must(t, Pack(dir, out))
	unpacked := filepath.Join(t.TempDir(), "unpacked")
	must(t, Unpack(out, unpacked))
	for _, f := range []string{"SKILL.md", "scripts/test.sh"} {
		if !paths.Exists(filepath.Join(unpacked, "test-skill", f)) {
			t.Error("missing", f)
		}
	}
	content, err := ReadSkillMD(out)
	must(t, err)
	if !strings.Contains(content, "name: test-skill") {
		t.Error(content)
	}
}

// The expected list is what the released Rust binary's walk produces: an
// excluded directory loses its own entry, not its contents.
func TestPackExclusions(t *testing.T) {
	root := filepath.Join(tree(t, map[string]string{
		"s/SKILL.md": md("s"), "s/.DS_Store": "", "s/a.pyc": "", "s/Thumbs.db": "", "s/script.sh": "",
		"s/node_modules/m.js": "", "s/tests/t.sh": "", "s/sub/tests/u.sh": "", "s/__pycache__/x.pyc": "",
	}), "s")
	out := filepath.Join(t.TempDir(), "s.skill")
	must(t, Pack(root, out))
	want := []string{"s/SKILL.md", "s/node_modules/m.js", "s/script.sh", "s/sub/", "s/sub/tests/", "s/sub/tests/u.sh", "s/tests/t.sh"}
	if got := entryNames(t, out); !slices.Equal(got, want) {
		t.Error(got)
	}
}

func TestPackErrors(t *testing.T) {
	empty := t.TempDir()
	out := filepath.Join(t.TempDir(), "o.skill")
	var own *Error
	if err := Pack(filepath.Join(empty, "no"), out); !errors.As(err, &own) || own.Kind != ErrNotFound {
		t.Error(err)
	}
	if err := Pack(empty, out); !errors.As(err, &own) || own.Kind != ErrMissingSkillMD {
		t.Error(err)
	}
	if _, err := ReadSkillMD(writeZip(t, "a.txt", "")); !errors.As(err, &own) || own.Kind != ErrMissingSkillMD {
		t.Error(err)
	}
}

func TestUnpackRefusesCollisions(t *testing.T) {
	archive := writeZip(t, "s/SKILL.md", md("s"), "s/assets/x.txt", "first", `s\assets\x.txt`, "second")
	out := filepath.Join(t.TempDir(), "out")
	err := Unpack(archive, out)
	var own *Error
	if !errors.As(err, &own) || own.Kind != ErrInvalidFormat || !strings.Contains(err.Error(), "two archive entries extract to the same path") {
		t.Error(err)
	}
	if paths.Exists(filepath.Join(out, "s", "assets", "x.txt")) {
		t.Error("something was written")
	}
}

func TestUnpackCannotEscape(t *testing.T) {
	archive := writeZip(t, "../../evil.txt", "1", "/abs/evil.txt", "2", `C:\win\evil.txt`, "3", "a/../../b.txt", "4")
	base := t.TempDir()
	out := filepath.Join(base, "one", "two")
	must(t, Unpack(archive, out))
	for _, f := range []string{"evil.txt", "abs/evil.txt", "win/evil.txt", "a/b.txt"} {
		if !paths.Exists(filepath.Join(out, filepath.FromSlash(f))) {
			t.Error("missing", f)
		}
	}
	if paths.Exists(filepath.Join(base, "evil.txt")) || paths.Exists(filepath.Join(base, "one", "evil.txt")) {
		t.Error("escaped")
	}
}

func TestMangledName(t *testing.T) {
	for in, want := range map[string][2]string{
		"a/b":              {"a/b", "a/b"},
		"a\x00/b":          {"a", "a"},
		`\\server\share\f`: {"f", "f"},
		"c:d:x/./y":        {"x/y", "x/y"},
		"CON.txt/a<b. ":    {"CON.txt/a<b. ", "_CON.txt/a-b"},
		"...":              {"...", "_"},
		"com¹/lpt0":        {"com¹/lpt0", "_com¹/lpt0"},
		"conın$":           {"conın$", "conın$"},

		// Prefixes as typed-path 0.13 parses them: one separator, then an
		// optional share.
		"//a//b":            {"b", "b"},
		"//a/b/c":           {"c", "c"},
		"///a/b":            {"a/b", "a/b"},
		`\\?\UNC\srv\shr\f`: {"f", "f"},
		"//?/UNC/srv//f":    {"f", "f"},
		`\\?\UNC\a/b\c\d`:   {"d", "d"},
		`\\?\unc\srv\f`:     {"srv/f", "srv/f"},
		`\\?\C:x\y`:         {"x/y", "x/y"},
		`\\?\a/b\c`:         {"c", "c"},
		`\\?\\a`:            {"a", "a"},
		`\\.\dev\f`:         {"f", "f"},
		`\\?\`:              {"", ""},
	} {
		if unix, win := mangledName(in, false), mangledName(in, true); unix != want[0] || win != want[1] {
			t.Errorf("%q: %q %q", in, unix, win)
		}
	}
	if got := decodeName("caf\x82"); got != "café" {
		t.Error(got)
	}
}

// Expected values are Rust's Path::new(name).parent().
func TestArchiveParent(t *testing.T) {
	for name, want := range map[string]string{
		"SKILL.md": "", "my-SKILL.md": "", "a/SKILL.md": "a", "a//SKILL.md": "a", "a/./SKILL.md": "a", "a/././/SKILL.md": "a",
		"a/b/SKILL.md": "a/b", "a./SKILL.md": "a.", "../SKILL.md": "..", "a/../SKILL.md": "a/..", "./SKILL.md": ".", ".//SKILL.md": ".",
		"././SKILL.md": ".", "/SKILL.md": "/", "//SKILL.md": "/", "/./SKILL.md": "/", "/a/SKILL.md": "/a", "a//b/SKILL.md": "a//b",
	} {
		for _, windows := range []bool{false, true} {
			if got, ok := archiveParent(name, windows); !ok || got != want {
				t.Errorf("%q (windows %t): %q %t, want %q", name, windows, got, ok, want)
			}
		}
	}
	// Windows prefixes as std::path parses them.
	for name, want := range map[string]string{
		"C:SKILL.md": "C:", "C:/SKILL.md": "C:/", `C:\a\SKILL.md`: `C:\a`,
		"//a/b/SKILL.md": "//a/b/", "//a//SKILL.md": "//a", `\\?\C:\SKILL.md`: `\\?\C:\`,
		`\\?\a\b/SKILL.md`: `\\?\a\`, `\\.\dev\SKILL.md`: `\\.\dev\`,
		`\\?\UNC\s\h\x\SKILL.md`: `\\?\UNC\s\h\x`,
	} {
		if got, ok := archiveParent(name, true); !ok || got != want {
			t.Errorf("%q: %q %t, want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"//a/SKILL.md", `\\?\SKILL.md`, `\\?\UNC\a\SKILL.md`, `\\.\SKILL.md`} {
		if got, ok := archiveParent(name, true); ok {
			t.Errorf("%q has parent %q", name, got)
		}
	}
}

// The root prefix of an absolute SKILL.md is "//", so nothing is listed.
func TestAbsoluteSkillMDListsNoResources(t *testing.T) {
	s, err := ParseSkillFile(writeZip(t, "/SKILL.md", md("ab"), "scripts/x.sh", "x", "/scripts/y.sh", "y", "//scripts/z.sh", "z"))
	must(t, err)
	if !slices.Equal(s.Scripts, []string{"scripts/z.sh"}) {
		t.Errorf("%q", s.Scripts)
	}
}
